package anthropic_test

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"testing"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/llm/llmclient"
)

func TestAPIErrorsAreProviderErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		status    int
		errorType string
		sentinel  error
		category  faults.Category
	}{
		{401, "authentication_error", llmclient.ErrDenied, faults.Unavailable},
		{402, "billing_error", llmclient.ErrDenied, faults.Unavailable},
		{403, "permission_error", llmclient.ErrDenied, faults.Unavailable},
		{404, "not_found_error", llmclient.ErrModelNotFound, faults.Unavailable},
		{408, "timeout_error", llmclient.ErrProviderTimeout, faults.Timeout},
		{422, "invalid_request_error", llmclient.ErrRejected, faults.Input},
		{429, "rate_limit_error", llmclient.ErrRateLimited, faults.Capacity},
		{500, "api_error", llmclient.ErrProviderUnavailable, faults.Unavailable},
		{504, "timeout_error", llmclient.ErrProviderTimeout, faults.Timeout},
		{529, "overloaded_error", llmclient.ErrOverloaded, faults.Capacity},
	}

	for _, tc := range cases {
		t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
			t.Parallel()

			h := newHost(t, failWith(tc.status, tc.errorType))

			_, err := client(t, noRetries(h), h.Client()).Complete(t.Context(), ask("hi"))

			assertCategory(t, err, tc.sentinel, tc.category, strconv.Itoa(tc.status))

			pe, ok := errors.AsType[*llmclient.ProviderError](err)
			require.True(t, ok)
			assert.Equal(t, "anthropic", pe.Provider)
			assert.Equal(t, tc.status, pe.StatusCode)
			assert.Equal(t, tc.errorType, pe.Type)

			apiErr, ok := errors.AsType[*sdk.Error](err)
			require.True(t, ok)
			assert.Equal(t, tc.status, apiErr.StatusCode)
		})
	}
}

func TestASpendLimitCodeIsDenied(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		status int
		code   string
	}{
		"tier spend cap":     {http.StatusTooManyRequests, "enforced_spend_limit_reached"},
		"contract spend cap": {http.StatusTooManyRequests, "contract_spend_limit_reached"},
		"linked org spend":   {http.StatusPaymentRequired, "linked_organization_spend_limit_reached"},
		"linked org billing": {http.StatusPaymentRequired, "linked_organization_billing_unavailable"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHost(t, func(w http.ResponseWriter, _ received) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error",`+
					`"message":"secret","details":{"error_code":`+quote(tc.code)+`}}}`)
			})

			_, err := client(t, noRetries(h), h.Client()).Complete(t.Context(), ask("hi"))

			assertCategory(t, err, llmclient.ErrDenied, faults.Unavailable, strconv.Itoa(tc.status))
			require.NotErrorIs(t, err, llmclient.ErrRateLimited)

			pe, ok := errors.AsType[*llmclient.ProviderError](err)
			require.True(t, ok)
			assert.Equal(t, "rate_limit_error", pe.Type)
			assert.Equal(t, tc.code, pe.Code)
		})
	}
}

func TestABillingErrorIsDeniedWhateverItsStatus(t *testing.T) {
	t.Parallel()

	h := newHost(t, failWith(http.StatusBadRequest, "billing_error"))

	_, err := client(t, noRetries(h), h.Client()).Complete(t.Context(), ask("hi"))

	assertCategory(t, err, llmclient.ErrDenied, faults.Unavailable, "400")
	require.NotErrorIs(t, err, llmclient.ErrRejected)
}

func TestAStreamsAPIErrorIsAProviderError(t *testing.T) {
	t.Parallel()

	h := newHost(t, failWith(http.StatusTooManyRequests, "rate_limit_error"))

	_, err := client(t, noRetries(h), h.Client()).Stream(t.Context(), ask("hi"), func(string) error { return nil })

	assertCategory(t, err, llmclient.ErrRateLimited, faults.Capacity, "429")
}

func TestAMidStreamRateLimitWithAnUnlistedCodeIsRateLimited(t *testing.T) {
	t.Parallel()

	h := newHost(t, sse(
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant",`+
			`"model":"claude-test","content":[],"stop_reason":null,"stop_sequence":null,`+
			`"usage":{"input_tokens":10,"output_tokens":1}}}`,
		`{"type":"error","error":{"type":"rate_limit_error","message":"secret",`+
			`"details":{"error_code":"ramp_limit_exceeded"}}}`,
	))

	_, err := client(t, noRetries(h), h.Client()).Stream(t.Context(), ask("hi"), func(string) error { return nil })

	assertCategory(t, err, llmclient.ErrRateLimited, faults.Capacity, "ramp_limit_exceeded")

	pe, ok := errors.AsType[*llmclient.ProviderError](err)
	require.True(t, ok)
	assert.Equal(t, "rate_limit_error", pe.Type)
	assert.Equal(t, "ramp_limit_exceeded", pe.Code)
}

func TestAMidStreamErrorIsClassifiedByItsType(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		errorType string
		sentinel  error
		category  faults.Category
	}{
		"overloaded": {"overloaded_error", llmclient.ErrOverloaded, faults.Capacity},
		"rate limit": {"rate_limit_error", llmclient.ErrRateLimited, faults.Capacity},
		"api error":  {"api_error", llmclient.ErrProviderUnavailable, faults.Unavailable},
		"timeout":    {"timeout_error", llmclient.ErrProviderTimeout, faults.Timeout},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHost(t, sse(
				`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant",`+
					`"model":"claude-test","content":[],"stop_reason":null,"stop_sequence":null,`+
					`"usage":{"input_tokens":10,"output_tokens":1}}}`,
				`{"type":"error","error":{"type":`+quote(tc.errorType)+`,"message":"your prompt was: secret"}}`,
			))

			_, err := client(
				t,
				noRetries(h),
				h.Client(),
			).Stream(t.Context(), ask("hi"), func(string) error { return nil })

			assertCategory(t, err, tc.sentinel, tc.category, tc.errorType)

			pe, ok := errors.AsType[*llmclient.ProviderError](err)
			require.True(t, ok)
			assert.Equal(t, http.StatusOK, pe.StatusCode)

			_, ok = errors.AsType[*sdk.Error](err)
			assert.True(t, ok)
		})
	}
}
