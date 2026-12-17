package openai_test

import (
	"errors"
	"net/http"
	"strconv"
	"testing"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/ssestream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/llm/llmclient"
	"go.saifmahmud.name/pkg/llm/llmclient/openai"
)

var statuses = []struct {
	status   int
	sentinel error
	category faults.Category
}{
	{401, llmclient.ErrDenied, faults.Unavailable},
	{403, llmclient.ErrDenied, faults.Unavailable},
	{404, llmclient.ErrModelNotFound, faults.Unavailable},
	{408, llmclient.ErrProviderTimeout, faults.Timeout},
	{422, llmclient.ErrRejected, faults.Input},
	{429, llmclient.ErrRateLimited, faults.Capacity},
	{500, llmclient.ErrProviderUnavailable, faults.Unavailable},
}

func TestAPIErrorsAreProviderErrors(t *testing.T) {
	t.Parallel()

	for _, tc := range statuses {
		t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
			t.Parallel()

			h := newHost(t, failWith(tc.status, "some_code"))

			_, err := client(t, noRetries(h), h.Client()).Complete(t.Context(), ask("hi"))

			assertCategory(t, err, tc.sentinel, tc.category, strconv.Itoa(tc.status))

			pe, ok := errors.AsType[*llmclient.ProviderError](err)
			require.True(t, ok)
			assert.Equal(t, "openai", pe.Provider)
			assert.Equal(t, tc.status, pe.StatusCode)
			assert.Equal(t, "invalid_request_error", pe.Type)
			assert.Equal(t, "some_code", pe.Code)

			apiErr, ok := errors.AsType[*sdk.Error](err)
			require.True(t, ok)
			assert.Equal(t, tc.status, apiErr.StatusCode)
		})
	}
}

func TestStreamAndEmbedAPIErrorsAreProviderErrors(t *testing.T) {
	t.Parallel()

	h := newHost(t, failWith(http.StatusTooManyRequests, "rate_limit_exceeded"))
	c := client(t, noRetries(h), h.Client())

	_, err := c.Stream(t.Context(), ask("hi"), func(string) error { return nil })
	assertCategory(t, err, llmclient.ErrRateLimited, faults.Capacity, "429")

	e, err := llmclient.NewEmbedder(llmclient.Params{
		Name: "vectors",
		Spec: llmclient.Spec{
			Config:   llmclient.Config{Provider: "openai", Model: "e-1", BaseURL: h.URL + "/v1"},
			Settings: llmclient.Settings{MaxRetries: new(0)},
		},
		Provider:   openai.New,
		HTTPClient: h.Client(),
	})
	require.NoError(t, err)

	_, _, err = e.Embed(t.Context(), []string{"a"})
	assertCategory(t, err, llmclient.ErrRateLimited, faults.Capacity, "429")

	_, ok := errors.AsType[*sdk.Error](err)
	assert.True(t, ok)
}

func TestExhaustedQuotaIsDenied(t *testing.T) {
	t.Parallel()

	h := newHost(t, failWith(http.StatusTooManyRequests, "insufficient_quota"))

	_, err := client(t, noRetries(h), h.Client()).Complete(t.Context(), ask("hi"))

	assertCategory(t, err, llmclient.ErrDenied, faults.Unavailable, "429")
	require.NotErrorIs(t, err, llmclient.ErrRateLimited)
}

func TestAPromptTheContentFilterRefusedIsContentFiltered(t *testing.T) {
	t.Parallel()

	h := newHost(t, failWith(http.StatusBadRequest, "content_filter"))

	_, err := client(t, noRetries(h), h.Client()).Complete(t.Context(), ask("hi"))

	assertCategory(t, err, llmclient.ErrContentFiltered, faults.Input, "CONTENT_FILTER")
	require.NotErrorIs(t, err, llmclient.ErrRejected)

	pe, ok := errors.AsType[*llmclient.ProviderError](err)
	require.True(t, ok)
	assert.Equal(t, http.StatusBadRequest, pe.StatusCode)

	_, ok = errors.AsType[*sdk.Error](err)
	assert.True(t, ok)
}

func TestAnyOtherBadRequestIsRejected(t *testing.T) {
	t.Parallel()

	h := newHost(t, failWith(http.StatusBadRequest, "invalid_schema"))

	_, err := client(t, noRetries(h), h.Client()).Complete(t.Context(), ask("hi"))

	assertCategory(t, err, llmclient.ErrRejected, faults.Input, "400")
	require.NotErrorIs(t, err, llmclient.ErrContentFiltered)
}

func TestAMidStreamErrorIsClassifiedByItsCode(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		event    string
		sentinel error
		category faults.Category
		code     string
	}{
		"server error": {
			event:    `{"error":{"message":"your prompt was: secret","type":"server_error","code":null}}`,
			sentinel: llmclient.ErrProviderUnavailable,
			category: faults.Unavailable,
			code:     "server_error",
		},
		"rate limit": {
			event:    `{"error":{"message":"secret","type":"requests","code":"rate_limit_exceeded"}}`,
			sentinel: llmclient.ErrRateLimited,
			category: faults.Capacity,
			code:     "rate_limit_exceeded",
		},
		"numeric code from a compatible host": {
			event:    `{"error":{"message":"secret","code":429,"type":"rate_limit_error"}}`,
			sentinel: llmclient.ErrRateLimited,
			category: faults.Capacity,
			code:     "rate_limit_error",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHost(t, sse(
				`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-test",`+
					`"choices":[{"index":0,"delta":{"content":"he"}}]}`,
				tc.event,
			))

			_, err := client(
				t,
				noRetries(h),
				h.Client(),
			).Stream(t.Context(), ask("hi"), func(string) error { return nil })

			assertCategory(t, err, tc.sentinel, tc.category, tc.code)

			_, ok := errors.AsType[*ssestream.StreamError](err)
			assert.True(t, ok)
		})
	}
}
