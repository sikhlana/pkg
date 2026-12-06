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

	"go.saifmahmud.name/pkg/config/configvalidator"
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
	c := build(t, httprestclient.Config{BaseURL: b.srv.URL})

	res, err := c.R().SetContext(t.Context()).Get("/")
	require.NoError(t, err)

	assert.Equal(t, http.StatusServiceUnavailable, res.StatusCode())
	assert.Equal(t, 1, b.requests())
}

func TestProviderWaitAboveTheDefaultMaximum(t *testing.T) {
	t.Parallel()

	cfg := httprestclient.Config{BaseURL: "https://api.test", RetryCount: 2, RetryWaitTime: 3 * time.Second}

	require.NoError(t, configvalidator.Validate(&cfg))

	c := build(t, cfg)

	assert.Equal(t, 3*time.Second, c.RetryWaitTime())
	assert.Equal(t, 3*time.Second, c.RetryMaxWaitTime())
}

func TestProviderMaximumBelowTheDefaultWait(t *testing.T) {
	t.Parallel()

	cfg := httprestclient.Config{BaseURL: "https://a.test", RetryCount: 3, RetryMaxWaitTime: 50 * time.Millisecond}

	require.NoError(t, configvalidator.Validate(&cfg))

	c := build(t, cfg)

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

	cfg := fast(b.srv.URL, 1)
	cfg.RetryMaxWaitTime = 100 * time.Millisecond

	res, err := build(t, cfg).R().SetContext(t.Context()).Get("/")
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

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := c.R().SetContext(ctx).Get("/")

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), time.Second)
	assert.Equal(t, 1, b.requests())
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

			cfg := fast(b.srv.URL, 2)
			cfg.RetryAllowNonIdempotent = tt.allow

			res, err := build(t, cfg).R().SetContext(t.Context()).SetBody(map[string]int{"amount": 7}).Post("/")
			require.NoError(t, err)

			assert.Equal(t, tt.want, res.StatusCode())
			assert.Equal(t, tt.requests, b.requests())
		})
	}
}

func TestProviderTimeoutBoundsEachAttempt(t *testing.T) {
	t.Parallel()

	b := newScripted(t, reply{status: http.StatusOK, delay: time.Second}, reply{status: http.StatusAccepted})

	cfg := fast(b.srv.URL, 1)
	cfg.Timeout = 100 * time.Millisecond

	res, err := build(t, cfg).R().SetContext(t.Context()).Get("/")
	require.NoError(t, err)

	assert.Equal(t, http.StatusAccepted, res.StatusCode())

	// The gap is measured between arrivals at the server, and the first arrival lags the start of the client's timeout
	// by however long sending took, so the gap can fall a little short of the timeout itself.
	gap := b.gap(t, 0)
	assert.GreaterOrEqual(t, gap, 90*time.Millisecond)
	assert.Less(t, gap, 500*time.Millisecond)
}

func TestProviderContextDeadlineBoundsTheWholeRequest(t *testing.T) {
	t.Parallel()

	b := newBackend(t, http.StatusServiceUnavailable)
	c := build(t, httprestclient.Config{BaseURL: b.srv.URL, RetryCount: 5})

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

	cfg := httprestclient.Config{
		Timeout:    3 * time.Second,
		BaseURL:    "https://api.test",
		RetryCount: 2,
	}
	hc := wrapped(t, cfg)
	transport := hc.Transport

	c, err := httprestclient.NewProvider(httprestclient.ProviderParams{})(cfg, hc)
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
		httprestclient.Config{BaseURL: "https://api.test"},
		nil,
	)

	require.ErrorIs(t, err, httprestclient.ErrNilClient)
}
