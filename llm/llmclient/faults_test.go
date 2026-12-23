package llmclient_test

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/llm/llmclient"
	"go.saifmahmud.name/pkg/llm/llmschema"
)

// failing returns a complete func failing with err.
func failing(err error) func(context.Context, llmclient.Request) (llmclient.Response, error) {
	return func(context.Context, llmclient.Request) (llmclient.Response, error) {
		return llmclient.Response{}, err
	}
}

// assertFault checks err matches sentinel, with category and code, and its message is msg with the code appended.
func assertFault(t *testing.T, err, sentinel error, category faults.Category, code, msg string) {
	t.Helper()

	require.ErrorIs(t, err, sentinel)

	gotCategory, ok := faults.CategoryOf(err)
	require.True(t, ok, "no category on %v", err)
	assert.Equal(t, category, gotCategory)

	gotCode, ok := faults.CodeOf(err)
	require.True(t, ok)
	assert.Equal(t, code, gotCode)

	if msg != "" {
		assert.EqualError(t, err, msg+" ("+code+")")
	}
}

// assertUncategorised checks err matches sentinel and reports no category and no code.
func assertUncategorised(t *testing.T, err, sentinel error) {
	t.Helper()

	require.ErrorIs(t, err, sentinel)

	_, ok := faults.CategoryOf(err)
	assert.False(t, ok, "category on %v", err)

	_, ok = faults.CodeOf(err)
	assert.False(t, ok)
}

func TestARefusalIsInput(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: failing(llmclient.ErrContentFiltered)}

	_, err := newClient(t, m, config("local"), nil).Complete(t.Context(), ask("hi"))

	assertFault(t, err, llmclient.ErrContentFiltered, faults.Input, "CONTENT_FILTER",
		llmclient.ErrContentFiltered.Error())
}

func TestAStreamedRefusalIsInput(t *testing.T) {
	t.Parallel()

	m := &fakeModel{
		stream: func(context.Context, llmclient.Request, func(string) error) (llmclient.StreamResult, error) {
			return llmclient.StreamResult{}, llmclient.ErrContentFiltered
		},
	}

	_, err := newClient(t, m, config("local"), nil).Stream(t.Context(), ask("hi"), func(string) error { return nil })

	assertFault(t, err, llmclient.ErrContentFiltered, faults.Input, "CONTENT_FILTER", "")
}

func TestAnInvalidAnswerIsInputAndKeepsItsViolations(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: answers(once, `{}`, `{}`)}

	_, _, err := llmclient.Structured[summary](t.Context(), newClient(t, m, config("local"), nil), ask("hi"))

	require.Error(t, err)

	// The message is today's, violations included, with the code appended.
	msg := err.Error()
	assert.Contains(t, msg, llmclient.ErrInvalidAnswer.Error())
	assert.Contains(t, msg, "summary")
	assertFault(
		t,
		err,
		llmclient.ErrInvalidAnswer,
		faults.Input,
		"INVALID_ANSWER",
		msg[:len(msg)-len(" (INVALID_ANSWER)")],
	)
}

func TestATruncatedAnswerIsInput(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: func(context.Context, llmclient.Request) (llmclient.Response, error) {
		return llmclient.Response{Text: `{"summ`, Stop: llmclient.StopLength}, nil
	}}

	_, _, err := llmclient.Structured[summary](t.Context(), newClient(t, m, config("local"), nil), ask("hi"))

	assertFault(t, err, llmclient.ErrTruncated, faults.Input, "TRUNCATED", llmclient.ErrTruncated.Error())
}

func TestCallTimeRefusalsAreInvalidRequests(t *testing.T) {
	t.Parallel()

	temperature := 0.2
	tooled := ask("hi")
	tooled.Tools = []llmclient.Tool{{Name: "look"}}

	cases := map[string]struct {
		call     func(c *llmclient.Client) error
		sentinel error
		msg      string
	}{
		"unsupported setting": {
			call: func(c *llmclient.Client) error {
				req := ask("hi")
				req.Temperature = &temperature
				_, err := c.Complete(t.Context(), req)

				return err
			},
			sentinel: llmclient.ErrUnsupportedSetting,
			msg:      "unsupported setting: temperature on provider local",
		},
		"empty final message": {
			call: func(c *llmclient.Client) error {
				_, err := c.Complete(t.Context(), llmclient.Request{})

				return err
			},
			sentinel: llmclient.ErrEmptyFinalMessage,
			msg:      llmclient.ErrEmptyFinalMessage.Error(),
		},
		"tools in a stream": {
			call: func(c *llmclient.Client) error {
				_, err := c.Stream(t.Context(), tooled, func(string) error { return nil })

				return err
			},
			sentinel: llmclient.ErrUnsupportedSetting,
			msg:      "unsupported setting: tools in a streamed request",
		},
		"tools in a structured request": {
			call: func(c *llmclient.Client) error {
				_, _, err := llmclient.Structured[summary](t.Context(), c, tooled)

				return err
			},
			sentinel: llmclient.ErrUnsupportedSetting,
			msg:      "unsupported setting: tools in a structured request",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := tc.call(newClient(t, &fakeModel{}, config("local"), nil))

			assertFault(t, err, tc.sentinel, faults.Input, "INVALID_REQUEST", tc.msg)
		})
	}
}

func TestAStreamOnlyClientsCompleteIsAnInvalidRequest(t *testing.T) {
	t.Parallel()

	m := &fakeModel{}

	c, err := llmclient.New(llmclient.Params{
		Name:       "chat",
		Spec:       config("local"),
		Provider:   m.provider(),
		StreamOnly: true,
	})
	require.NoError(t, err)

	_, err = c.Complete(t.Context(), ask("hi"))

	assertFault(t, err, llmclient.ErrStreamOnly, faults.Input, "INVALID_REQUEST", llmclient.ErrStreamOnly.Error())
}

func TestCallTimeSchemaFailuresAreInvalidRequests(t *testing.T) {
	t.Parallel()

	shapeless := errors.New("can't shape this schema")
	uncompilable := jsontext.Value(`{"type":"object","properties":{"summary":{"type":"string","pattern":"("}},` +
		`"required":["summary"],"additionalProperties":false}`)

	cases := map[string]struct {
		call func(c *llmclient.Client) error
		is   error
	}{
		"shaping in Complete": {
			call: func(c *llmclient.Client) error {
				req := ask("hi")
				req.Schema = &llmclient.Schema{Name: "summary", Schema: uncompilable}
				_, err := c.Complete(t.Context(), req)

				return err
			},
			is: shapeless,
		},
		"building in Structured": {
			call: func(c *llmclient.Client) error {
				_, _, err := llmclient.Structured[labelled](t.Context(), c, ask("hi"))

				return err
			},
			is: llmschema.ErrOpenObject,
		},
		"compiling in Structured": {
			call: func(c *llmclient.Client) error {
				req := ask("hi")
				req.Schema = &llmclient.Schema{Name: "summary", Schema: uncompilable}
				_, _, err := llmclient.Structured[summary](t.Context(), c, req)

				return err
			},
			is: llmschema.ErrInvalidSchema,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			m := &fakeModel{wire: func(any) (jsontext.Value, error) { return nil, shapeless }}

			err := tc.call(newClient(t, m, config("local"), nil))

			msg := err.Error()
			assertFault(t, err, tc.is, faults.Input, "INVALID_REQUEST", strings.TrimSuffix(msg, " (INVALID_REQUEST)"))
			require.ErrorIs(t, err, llmclient.ErrInvalidRequest)
			assert.Empty(t, m.Requests())
		})
	}
}

func TestStreamCallbackErrorsComeBackUnchanged(t *testing.T) {
	t.Parallel()

	m := &fakeModel{stream: func(
		_ context.Context,
		_ llmclient.Request,
		onDelta func(string) error,
	) (llmclient.StreamResult, error) {
		return llmclient.StreamResult{}, fmt.Errorf("handing a piece: %w", onDelta("piece"))
	}}
	c := newClient(t, m, config("local"), nil)

	t.Run("wrapping a sentinel", func(t *testing.T) {
		t.Parallel()

		mine := fmt.Errorf("my sink gave up: %w", llmclient.ErrTruncated)

		_, err := c.Stream(t.Context(), ask("hi"), func(string) error { return mine })

		assert.Same(t, mine, err)
		assertUncategorised(t, err, llmclient.ErrTruncated)
	})

	t.Run("another call's fault", func(t *testing.T) {
		t.Parallel()

		other := &fakeModel{complete: failing(&llmclient.ProviderError{Provider: "local", StatusCode: 429})}
		_, fault := newClient(t, other, config("local"), nil).Complete(t.Context(), ask("hi"))
		require.ErrorIs(t, fault, llmclient.ErrRateLimited)

		_, err := c.Stream(t.Context(), ask("hi"), func(string) error { return fault })

		assert.Same(t, fault, err)
	})
}

func TestStartupAndUnclassifiedFailuresStayUncategorised(t *testing.T) {
	t.Parallel()

	t.Run("build-time unsupported setting", func(t *testing.T) {
		t.Parallel()

		cfg := config("local")
		cfg.HTTP = httpclient.Settings{Timeout: time.Second}

		_, err := llmclient.New(llmclient.Params{Name: "chat", Spec: cfg, Provider: (&fakeModel{}).provider()})

		assertUncategorised(t, err, llmclient.ErrUnsupportedSetting)
	})

	t.Run("no choices", func(t *testing.T) {
		t.Parallel()

		m := &fakeModel{complete: failing(llmclient.ErrNoChoices)}

		_, err := newClient(t, m, config("local"), nil).Complete(t.Context(), ask("hi"))

		assertUncategorised(t, err, llmclient.ErrNoChoices)
	})

	t.Run("incomplete stream", func(t *testing.T) {
		t.Parallel()

		m := &fakeModel{stream: func(
			context.Context,
			llmclient.Request,
			func(string) error,
		) (llmclient.StreamResult, error) {
			return llmclient.StreamResult{}, nil
		}}

		_, err := newClient(
			t,
			m,
			config("local"),
			nil,
		).Stream(t.Context(), ask("hi"), func(string) error { return nil })

		assertUncategorised(t, err, llmclient.ErrStreamIncomplete)
	})

	t.Run("embedding mismatch", func(t *testing.T) {
		t.Parallel()

		m := &fakeModel{embed: func(context.Context, []string) ([][]float32, llmclient.Usage, error) {
			return [][]float32{{1}}, llmclient.Usage{}, nil
		}}

		e, err := llmclient.NewEmbedder(
			llmclient.Params{Name: "vectors", Spec: config("local"), Provider: m.provider()},
		)
		require.NoError(t, err)

		_, _, err = e.Embed(t.Context(), []string{"a", "b"})

		assertUncategorised(t, err, llmclient.ErrEmbeddingMismatch)
	})

	t.Run("context", func(t *testing.T) {
		t.Parallel()

		m := &fakeModel{complete: func(ctx context.Context, _ llmclient.Request) (llmclient.Response, error) {
			<-ctx.Done()

			return llmclient.Response{}, ctx.Err()
		}}

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := newClient(t, m, config("local"), nil).Complete(ctx, ask("hi"))

		assertUncategorised(t, err, context.Canceled)
	})

	t.Run("onDelta", func(t *testing.T) {
		t.Parallel()

		stop := errors.New("stop reading")
		m := &fakeModel{stream: func(
			_ context.Context,
			_ llmclient.Request,
			onDelta func(string) error,
		) (llmclient.StreamResult, error) {
			return llmclient.StreamResult{}, onDelta("piece")
		}}

		_, err := newClient(
			t,
			m,
			config("local"),
			nil,
		).Stream(t.Context(), ask("hi"), func(string) error { return stop })

		assertUncategorised(t, err, stop)
	})
}

// sdkError stands in for an SDK error, its message carrying the provider's body.
type sdkError struct {
	body string
}

func (e *sdkError) Error() string {
	return "sdk: " + e.body
}

func TestProviderStatusesMapToTheirSentinels(t *testing.T) {
	t.Parallel()

	cases := []struct {
		status   int
		sentinel error
		category faults.Category
	}{
		{400, llmclient.ErrRejected, faults.Input},
		{401, llmclient.ErrDenied, faults.Unavailable},
		{402, llmclient.ErrDenied, faults.Unavailable},
		{403, llmclient.ErrDenied, faults.Unavailable},
		{404, llmclient.ErrModelNotFound, faults.Unavailable},
		{408, llmclient.ErrProviderTimeout, faults.Timeout},
		{409, llmclient.ErrProviderUnavailable, faults.Unavailable},
		{413, llmclient.ErrRejected, faults.Input},
		{418, llmclient.ErrRejected, faults.Input},
		{422, llmclient.ErrRejected, faults.Input},
		{429, llmclient.ErrRateLimited, faults.Capacity},
		{500, llmclient.ErrProviderUnavailable, faults.Unavailable},
		{504, llmclient.ErrProviderTimeout, faults.Timeout},
		{503, llmclient.ErrProviderUnavailable, faults.Unavailable},
		{529, llmclient.ErrOverloaded, faults.Capacity},
	}

	for _, tc := range cases {
		t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
			t.Parallel()

			sdk := &sdkError{body: "your prompt was: secret"}
			m := &fakeModel{complete: failing(fmt.Errorf("calling: %w", &llmclient.ProviderError{
				Provider:   "local",
				StatusCode: tc.status,
				Type:       "some_error",
				Err:        sdk,
			}))}

			_, err := newClient(t, m, config("local"), nil).Complete(t.Context(), ask("hi"))

			code := strconv.Itoa(tc.status)
			assertFault(t, err, tc.sentinel, tc.category, code,
				"calling: provider local answered "+code+": some_error")
			assert.NotContains(t, err.Error(), "secret")

			pe, ok := errors.AsType[*llmclient.ProviderError](err)
			require.True(t, ok)
			assert.Equal(t, tc.status, pe.StatusCode)

			got, ok := errors.AsType[*sdkError](err)
			require.True(t, ok)
			assert.Same(t, sdk, got)
		})
	}
}

func TestExhaustedCreditIsDeniedWhateverItsStatus(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		status    int
		errorType string
	}{
		"anthropic billing at 400": {400, "billing_error"},
		"anthropic billing at 402": {402, "billing_error"},
		"openai quota at 429":      {429, "insufficient_quota"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			m := &fakeModel{complete: failing(&llmclient.ProviderError{
				Provider:   "local",
				StatusCode: tc.status,
				Type:       tc.errorType,
			})}

			_, err := newClient(t, m, config("local"), nil).Complete(t.Context(), ask("hi"))

			code := strconv.Itoa(tc.status)
			assertFault(t, err, llmclient.ErrDenied, faults.Unavailable, code,
				"provider local answered "+code+": "+tc.errorType)
		})
	}
}

func TestACallTimeRefusalWithItsOwnSentinelIsNotErrInvalidRequest(t *testing.T) {
	t.Parallel()

	temperature := 0.2
	req := ask("hi")
	req.Temperature = &temperature

	_, err := newClient(t, &fakeModel{}, config("local"), nil).Complete(t.Context(), req)

	assertFault(t, err, llmclient.ErrUnsupportedSetting, faults.Input, "INVALID_REQUEST", "")
	require.NotErrorIs(t, err, llmclient.ErrInvalidRequest)
}

func TestKnownCodesWinOverTheTypeAndUnknownOnesFallBackToIt(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		status    int
		errorType string
		code      string
		sentinel  error
		category  faults.Category
		faultCode string
		msg       string
	}{
		"rate limit with an unlisted code mid-stream": {
			200, "rate_limit_error", "ramp_limit_exceeded", llmclient.ErrRateLimited, faults.Capacity,
			"ramp_limit_exceeded", "provider local reported an error: rate_limit_error, code ramp_limit_exceeded",
		},
		"billing error with an unlisted code": {
			400, "billing_error", "some_new_code", llmclient.ErrDenied, faults.Unavailable,
			"400", "provider local answered 400: billing_error, code some_new_code (400)",
		},
		"spend limit code under a rate-limit type": {
			429, "rate_limit_error", "enforced_spend_limit_reached", llmclient.ErrDenied, faults.Unavailable,
			"429", "provider local answered 429: rate_limit_error, code enforced_spend_limit_reached (429)",
		},
		"openai credit code under insufficient_quota": {
			429, "insufficient_quota", "credit_balance_exhausted", llmclient.ErrDenied, faults.Unavailable,
			"429", "",
		},
		"openai spend limit code": {
			429, "requests", "organization_spend_limit_exceeded", llmclient.ErrDenied, faults.Unavailable,
			"429", "",
		},
		"openai rate limit code mid-stream": {
			0, "requests", "rate_limit_exceeded", llmclient.ErrRateLimited, faults.Capacity,
			"rate_limit_exceeded", "",
		},
		"content filter code": {
			400, "invalid_request_error", "content_filter", llmclient.ErrContentFiltered, faults.Input,
			"CONTENT_FILTER", "",
		},
		"code alone": {
			0, "", "server_is_overloaded", llmclient.ErrProviderUnavailable, faults.Unavailable,
			"server_is_overloaded", "provider local reported an error: code server_is_overloaded",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			m := &fakeModel{complete: failing(&llmclient.ProviderError{
				Provider:   "local",
				StatusCode: tc.status,
				Type:       tc.errorType,
				Code:       tc.code,
			})}

			_, err := newClient(t, m, config("local"), nil).Complete(t.Context(), ask("hi"))

			assertFault(t, err, tc.sentinel, tc.category, tc.faultCode, "")

			if tc.msg != "" {
				require.EqualError(t, err, tc.msg)
			}

			if errors.Is(tc.sentinel, llmclient.ErrContentFiltered) {
				require.NotErrorIs(t, err, llmclient.ErrRejected)
			}
		})
	}
}

func TestExhaustedCreditMidStreamIsDenied(t *testing.T) {
	t.Parallel()

	for _, errorType := range []string{"billing_error", "insufficient_quota"} {
		t.Run(errorType, func(t *testing.T) {
			t.Parallel()

			m := &fakeModel{stream: func(
				context.Context,
				llmclient.Request,
				func(string) error,
			) (llmclient.StreamResult, error) {
				return llmclient.StreamResult{}, &llmclient.ProviderError{
					Provider:   "local",
					StatusCode: 200,
					Type:       errorType,
				}
			}}

			_, err := newClient(
				t,
				m,
				config("local"),
				nil,
			).Stream(t.Context(), ask("hi"), func(string) error { return nil })

			assertFault(t, err, llmclient.ErrDenied, faults.Unavailable, errorType, "")
			assert.EqualError(t, err, "provider local reported an error: "+errorType)
		})
	}
}

func TestPreSendToolFailuresAreInvalidRequests(t *testing.T) {
	t.Parallel()

	unencodable := llmclient.Tool{Name: "look", Parameters: map[string]any{"type": "object", "f": func() {}}}

	t.Run("Complete", func(t *testing.T) {
		t.Parallel()

		m := &fakeModel{}
		req := ask("hi")
		req.Tools = []llmclient.Tool{unencodable}

		_, err := newClient(t, m, config("local"), nil).Complete(t.Context(), req)

		require.Error(t, err)
		assertFault(t, err, llmclient.ErrInvalidRequest, faults.Input, "INVALID_REQUEST",
			strings.TrimSuffix(err.Error(), " (INVALID_REQUEST)"))
		assert.Empty(t, m.Requests())
	})

	t.Run("Stream", func(t *testing.T) {
		t.Parallel()

		m := &fakeModel{}
		req := ask("hi")
		req.Tools = []llmclient.Tool{unencodable}

		_, err := newClient(t, m, config("local"), nil).Stream(t.Context(), req, func(string) error { return nil })

		assertFault(t, err, llmclient.ErrUnsupportedSetting, faults.Input, "INVALID_REQUEST", "")
		assert.Empty(t, m.Requests())
	})
}

func TestMidStreamErrorsMapByType(t *testing.T) {
	t.Parallel()

	cases := []struct {
		status    int
		errorType string
		sentinel  error
		category  faults.Category
		code      string
	}{
		{200, "overloaded_error", llmclient.ErrOverloaded, faults.Capacity, "overloaded_error"},
		{200, "rate_limit_error", llmclient.ErrRateLimited, faults.Capacity, "rate_limit_error"},
		{200, "api_error", llmclient.ErrProviderUnavailable, faults.Unavailable, "api_error"},
		{0, "overloaded_error", llmclient.ErrOverloaded, faults.Capacity, "overloaded_error"},
		{0, "rate_limit_error", llmclient.ErrRateLimited, faults.Capacity, "rate_limit_error"},
		{0, "server_error", llmclient.ErrProviderUnavailable, faults.Unavailable, "server_error"},
		{200, "timeout_error", llmclient.ErrProviderTimeout, faults.Timeout, "timeout_error"},
		{0, "", llmclient.ErrProviderUnavailable, faults.Unavailable, "STREAM_ERROR"},
	}

	for _, tc := range cases {
		t.Run(strconv.Itoa(tc.status)+" "+tc.errorType, func(t *testing.T) {
			t.Parallel()

			m := &fakeModel{stream: func(
				context.Context,
				llmclient.Request,
				func(string) error,
			) (llmclient.StreamResult, error) {
				return llmclient.StreamResult{}, &llmclient.ProviderError{
					Provider:   "local",
					StatusCode: tc.status,
					Type:       tc.errorType,
					Err:        &sdkError{body: "secret"},
				}
			}}

			_, err := newClient(
				t,
				m,
				config("local"),
				nil,
			).Stream(t.Context(), ask("hi"), func(string) error { return nil })

			assertFault(t, err, tc.sentinel, tc.category, tc.code, "")

			// The code is the type, which the message already ends with, so it isn't repeated.
			want := "provider local reported an error: " + tc.errorType

			if tc.errorType == "" {
				want = "provider local reported an error (STREAM_ERROR)"
			}

			assert.EqualError(t, err, want)
		})
	}
}

func TestASentinelBeatsTheProviderErrorBeneathIt(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: failing(fmt.Errorf("%w: %w", llmclient.ErrContentFiltered, &llmclient.ProviderError{
		Provider:   "local",
		StatusCode: 400,
		Type:       "content_filter",
		Err:        &sdkError{body: "secret"},
	}))}

	_, err := newClient(t, m, config("local"), nil).Complete(t.Context(), ask("hi"))

	assertFault(t, err, llmclient.ErrContentFiltered, faults.Input, "CONTENT_FILTER", "")
	require.NotErrorIs(t, err, llmclient.ErrRejected)
	assert.NotContains(t, err.Error(), "secret")
}

func TestEmbedFailuresAreClassified(t *testing.T) {
	t.Parallel()

	m := &fakeModel{embed: func(context.Context, []string) ([][]float32, llmclient.Usage, error) {
		return nil, llmclient.Usage{}, &llmclient.ProviderError{Provider: "local", StatusCode: 429}
	}}

	e, err := llmclient.NewEmbedder(llmclient.Params{Name: "vectors", Spec: config("local"), Provider: m.provider()})
	require.NoError(t, err)

	_, _, err = e.Embed(t.Context(), []string{"a"})

	assertFault(t, err, llmclient.ErrRateLimited, faults.Capacity, "429", "")
	assert.EqualError(t, err, "provider local answered 429")
}

func TestARateLimitIsRecordedClassified(t *testing.T) {
	t.Parallel()

	tel := newTelemetryRecorder()
	rec := &spyRecorder{}
	m := &fakeModel{complete: failing(&llmclient.ProviderError{Provider: "local", StatusCode: 429})}

	c, err := llmclient.New(llmclient.Params{
		Name:           "chat",
		Spec:           config("local"),
		Provider:       m.provider(),
		TracerProvider: tel.tp,
		MeterProvider:  tel.mp,
		Recorder:       rec,
	})
	require.NoError(t, err)

	_, err = c.Complete(t.Context(), ask("hi"))
	require.ErrorIs(t, err, llmclient.ErrRateLimited)

	calls := rec.Calls()
	require.Len(t, calls, 1)
	require.ErrorIs(t, calls[0].Err, llmclient.ErrRateLimited)

	category, ok := faults.CategoryOf(calls[0].Err)
	require.True(t, ok)
	assert.Equal(t, faults.Capacity, category)

	assertSpan(t, tel, llmclient.Usage{}, "", "", "rate_limited")
	assertMetrics(t, tel, llmclient.Usage{}, "rate_limited")
}

func TestTheNewFailuresHaveTheirOwnErrorType(t *testing.T) {
	t.Parallel()

	cases := map[int]string{
		400: "rejected",
		401: "denied",
		404: "model_not_found",
		408: "provider_timeout",
		429: "rate_limited",
		500: "provider_unavailable",
		529: "overloaded",
	}

	for status, want := range cases {
		t.Run(want, func(t *testing.T) {
			t.Parallel()

			tel := newTelemetryRecorder()
			m := &fakeModel{complete: failing(&llmclient.ProviderError{Provider: "local", StatusCode: status})}

			c, err := llmclient.New(llmclient.Params{
				Name:           "chat",
				Spec:           config("local"),
				Provider:       m.provider(),
				TracerProvider: tel.tp,
			})
			require.NoError(t, err)

			_, err = c.Complete(t.Context(), ask("hi"))
			require.Error(t, err)

			assertSpan(t, tel, llmclient.Usage{}, "", "", want)
		})
	}
}

// The interfaces httpproblem reads a problem's members through, mirrored so this module needn't import it.
type (
	coder interface {
		error
		Code() string
	}
	statusCoder interface {
		error
		StatusCode() int
	}
	titler interface {
		error
		Title() string
	}
	detailer interface {
		error
		Detail() string
	}
	typer interface {
		error
		Type() string
	}
	instancer interface {
		error
		Instance() string
	}
	extender interface {
		error
		Extensions() map[string]any
	}
	headerer interface {
		error
		Header() http.Header
	}
)

func TestFaultsAddNothingToProblems(t *testing.T) {
	t.Parallel()

	pe := &llmclient.ProviderError{Provider: "local", StatusCode: 429, Type: "rate_limit_error"}
	m := &fakeModel{complete: failing(pe)}

	_, fault := newClient(t, m, config("local"), nil).Complete(t.Context(), ask("hi"))
	require.Error(t, fault)

	for name, err := range map[string]error{"fault": fault, "provider error": pe} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.NotImplements(t, (*coder)(nil), err)
			assert.NotImplements(t, (*statusCoder)(nil), err)
			assert.NotImplements(t, (*titler)(nil), err)
			assert.NotImplements(t, (*detailer)(nil), err)
			assert.NotImplements(t, (*typer)(nil), err)
			assert.NotImplements(t, (*instancer)(nil), err)
			assert.NotImplements(t, (*extender)(nil), err)
			assert.NotImplements(t, (*headerer)(nil), err)
		})
	}
}
