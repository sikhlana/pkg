package httprestclient_test

import (
	"context"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"resty.dev/v3"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httprestclient"
)

func TestProviderJoinsRelativeURLsUnderTheBaseURL(t *testing.T) {
	t.Parallel()

	api := newBackend(t, http.StatusOK)
	other := newBackend(t, http.StatusOK)
	c := build(t, fast(api.srv.URL+"/v1", 0))

	for _, u := range []string{"users/7", "/users/7?expand=1"} {
		_, err := c.R().SetContext(t.Context()).Get(u)
		require.NoError(t, err)
	}

	_, err := c.R().SetContext(t.Context()).Get(other.srv.URL + "/health")
	require.NoError(t, err)

	assert.Equal(t, []string{"/v1/users/7", "/v1/users/7?expand=1"}, api.received())
	assert.Equal(t, []string{"/health"}, other.received())
}

func TestProviderRetryIsOffByDefault(t *testing.T) {
	t.Parallel()

	b := newBackend(t, http.StatusServiceUnavailable, http.StatusOK)
	c := build(t, base(b.srv.URL))

	res, err := c.R().SetContext(t.Context()).Get("/")
	require.NoError(t, err)

	assert.Equal(t, http.StatusServiceUnavailable, res.StatusCode())
	assert.Equal(t, 1, b.requests())
}

func TestProviderWaitAboveTheDefaultMaximum(t *testing.T) {
	t.Parallel()

	spec := base("https://api.test")
	spec.RetryCount = 2
	spec.RetryWaitTime = 3 * time.Second

	c := build(t, spec)

	assert.Equal(t, 3*time.Second, c.RetryWaitTime())
	assert.Equal(t, 3*time.Second, c.RetryMaxWaitTime())
}

func TestProviderMaximumBelowTheDefaultWait(t *testing.T) {
	t.Parallel()

	spec := base("https://a.test")
	spec.RetryCount = 3
	spec.RetryMaxWaitTime = 50 * time.Millisecond

	c := build(t, spec)

	assert.Equal(t, 50*time.Millisecond, c.RetryWaitTime())
	assert.Equal(t, 50*time.Millisecond, c.RetryMaxWaitTime())
}

func TestProviderRetries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		statuses []int
		want     int
		requests int
	}{
		{name: "a transient 503", statuses: []int{503, 200}, want: 200, requests: 2},
		{name: "a 429", statuses: []int{429, 200}, want: 200, requests: 2},
		{name: "retries run out", statuses: []int{500}, want: 500, requests: 3},
		{name: "a 404", statuses: []int{404, 200}, want: 404, requests: 1},
		{name: "a 501", statuses: []int{501, 200}, want: 501, requests: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			b := newBackend(t, tt.statuses...)
			c := build(t, fast(b.srv.URL, 2))

			res, err := c.R().SetContext(t.Context()).Get("/")
			require.NoError(t, err)

			assert.Equal(t, tt.want, res.StatusCode())
			assert.Equal(t, tt.requests, b.requests())
		})
	}
}

func TestProviderHonoursRetryAfterBeyondTheMaximum(t *testing.T) {
	t.Parallel()

	b := newScripted(t, reply{status: http.StatusTooManyRequests, retryAfter: "1"}, reply{status: http.StatusOK})

	spec := fast(b.srv.URL, 1)
	spec.RetryMaxWaitTime = 100 * time.Millisecond

	res, err := build(t, spec).R().SetContext(t.Context()).Get("/")
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, res.StatusCode())

	gap := b.gap(t, 0)
	assert.GreaterOrEqual(t, gap, 950*time.Millisecond)
	assert.Less(t, gap, 2*time.Second)
}

func TestProviderLongRetryAfterEndsAtTheDeadline(t *testing.T) {
	t.Parallel()

	b := newScripted(t, reply{status: http.StatusServiceUnavailable, retryAfter: "3600"})
	c := build(t, fast(b.srv.URL, 1))

	// Long enough that the only attempt, a real local call, fits in it on a busy machine.
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	start := time.Now()
	_, err := c.R().SetContext(ctx).Get("/")

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 5*time.Second)
	assert.Equal(t, 1, b.requests())
}

// apiError is an API's error body.
type apiError struct {
	Code    string `json:"code"`
	RetryIn int    `json:"retry_in"`
}

// The answers a retried request gets in the error result tests.
var (
	overloaded = reply{status: http.StatusServiceUnavailable, json: `{"code":"overloaded","retry_in":5}`}
	notFound   = reply{status: http.StatusNotFound, json: `{"code":"not_found"}`}
	fine       = reply{status: http.StatusOK, json: `{}`}
)

func TestProviderErrorResultHoldsOnlyTheLastAnswer(t *testing.T) {
	t.Parallel()

	jsonCodec := []httpnegotiation.Codec{httpnegotiation.JSON{}}

	for _, tt := range []struct {
		name   string
		codecs []httpnegotiation.Codec
		script []reply
		opt    func(r *resty.Request)
		want   apiError
	}{
		{name: "another failure", codecs: jsonCodec, script: []reply{overloaded, notFound}, want: apiError{Code: "not_found"}},
		{name: "resty's own JSON", script: []reply{overloaded, notFound}, want: apiError{Code: "not_found"}},
		{name: "a success", codecs: jsonCodec, script: []reply{overloaded, fine}},
		{
			name:   "a success, with a result",
			codecs: jsonCodec,
			script: []reply{overloaded, fine},
			opt:    func(r *resty.Request) { r.SetResult(&map[string]any{}) },
		},
		{
			name:   "a request with retry hooks of its own",
			codecs: jsonCodec,
			script: []reply{overloaded, notFound},
			opt:    func(r *resty.Request) { r.SetRetryHooks(func(*resty.Response, error) {}) },
			want:   apiError{Code: "not_found"},
		},
		{name: "the same failure again", codecs: jsonCodec, script: []reply{overloaded}, want: apiError{"overloaded", 5}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got apiError

			spec := fast(newScripted(t, tt.script...).srv.URL, 1)
			provider := httprestclient.NewProvider(httprestclient.ProviderParams{Codecs: tt.codecs})

			c, err := provider(spec, wrapped(t, spec))
			require.NoError(t, err)

			r := c.R().SetContext(t.Context()).SetResultError(&got)

			if tt.opt != nil {
				tt.opt(r)
			}

			_, err = r.Get("/")
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestProviderErrorResultOfTheClientsTypeHoldsOnlyTheLastAnswer(t *testing.T) {
	t.Parallel()

	c := build(t, fast(newScripted(t, overloaded, notFound).srv.URL, 1)).SetResultError(apiError{})

	res, err := c.R().SetContext(t.Context()).Get("/")
	require.NoError(t, err)
	assert.Equal(t, &apiError{Code: "not_found"}, res.ResultError())
}

func TestProviderErrorResultStaysWhenARetryNeverGoesOut(t *testing.T) {
	t.Parallel()

	answer := overloaded
	answer.retryAfter = "3600"

	// Long enough that the only attempt, a real local call, fits in it on a busy machine.
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	var got apiError

	_, err := build(t, fast(newScripted(t, answer).srv.URL, 1)).R().SetContext(ctx).SetResultError(&got).Get("/")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Equal(t, apiError{Code: "overloaded", RetryIn: 5}, got, "the last answer is still the 503")
}

func TestProviderRetriesNonIdempotentMethodsOnlyWhenAllowed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		allow    bool
		want     int
		requests int
	}{
		{name: "not allowed", want: http.StatusServiceUnavailable, requests: 1},
		{name: "allowed", allow: true, want: http.StatusOK, requests: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			b := newBackend(t, http.StatusServiceUnavailable, http.StatusOK)

			spec := fast(b.srv.URL, 2)
			spec.RetryAllowNonIdempotent = tt.allow

			res, err := build(t, spec).R().SetContext(t.Context()).SetBody(map[string]int{"amount": 7}).Post("/")
			require.NoError(t, err)

			assert.Equal(t, tt.want, res.StatusCode())
			assert.Equal(t, tt.requests, b.requests())
		})
	}
}

func TestProviderTimeoutBoundsEachAttempt(t *testing.T) {
	t.Parallel()

	b := newScripted(t, reply{status: http.StatusOK, delay: 10 * time.Second}, reply{status: http.StatusAccepted})

	// Long enough that the second attempt, a real local call, fits in it on a busy machine.
	spec := fast(b.srv.URL, 1)
	spec.Timeout = time.Second

	c := build(t, spec)

	// Timed here rather than between arrivals at the server: the first arrival lags the start of its attempt's timeout,
	// by more the busier the machine is.
	start := time.Now()
	res, err := c.R().SetContext(t.Context()).Get("/")
	elapsed := time.Since(start)

	require.NoError(t, err)

	assert.Equal(t, http.StatusAccepted, res.StatusCode())
	assert.Equal(t, 2, b.requests())
	assert.GreaterOrEqual(t, elapsed, spec.Timeout)
	assert.Less(t, elapsed, 5*time.Second)
}

func TestProviderContextDeadlineBoundsTheWholeRequest(t *testing.T) {
	t.Parallel()

	b := newBackend(t, http.StatusServiceUnavailable)
	spec := base(b.srv.URL)
	spec.RetryCount = 5

	c := build(t, spec)

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := c.R().SetContext(ctx).Get("/")

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), time.Second)
	assert.Less(t, b.requests(), 6)
}

func TestProviderRestyLogsNothing(t *testing.T) { //nolint:paralleltest // It replaces os.Stderr.
	r, w, err := os.Pipe()
	require.NoError(t, err)

	stderr := os.Stderr

	setStderr(w)

	t.Cleanup(func() { setStderr(stderr) })

	b := newBackend(t, http.StatusServiceUnavailable)

	// Built after the swap, since resty's default logger captures os.Stderr when the client is created. A token over
	// plain HTTP makes resty warn on every attempt.
	res, err := build(t, fast(b.srv.URL, 2)).R().SetContext(t.Context()).SetAuthToken("secret").Get("/")
	require.NoError(t, err)

	setStderr(stderr)

	require.NoError(t, w.Close())

	written, err := io.ReadAll(r)
	require.NoError(t, err)

	assert.Equal(t, http.StatusServiceUnavailable, res.StatusCode())
	assert.Equal(t, 3, b.requests())
	assert.Empty(t, string(written))
}

// setStderr replaces os.Stderr with f.
func setStderr(f *os.File) {
	os.Stderr = f //nolint:reassign // resty's default logger writes to os.Stderr, so the test has to capture it.
}

func TestProviderKeepsTheWrappedClient(t *testing.T) {
	t.Parallel()

	spec := base("https://api.test")
	spec.Timeout = 3 * time.Second
	spec.RetryCount = 2

	hc := wrapped(t, spec)
	transport := hc.Transport

	c, err := httprestclient.NewProvider(httprestclient.ProviderParams{})(spec, hc)
	require.NoError(t, err)

	assert.Same(t, hc, c.Client())
	assert.Equal(t, 3*time.Second, hc.Timeout)
	assert.Same(t, transport, hc.Transport)
	assert.Nil(t, hc.Jar)
	assert.Nil(t, hc.CheckRedirect)
}

func TestProviderFailsForANilClient(t *testing.T) {
	t.Parallel()

	_, err := httprestclient.NewProvider(
		httprestclient.ProviderParams{},
	)(
		base("https://api.test"),
		nil,
	)

	require.ErrorIs(t, err, httprestclient.ErrNilClient)
}
