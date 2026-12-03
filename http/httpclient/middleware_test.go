package httpclient_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpclient"
)

// trail records the order middleware and the transport see a request in.
type trail struct {
	mu    sync.Mutex
	steps []string
}

func (tr *trail) add(step string) {
	tr.mu.Lock()
	defer tr.mu.Unlock()

	tr.steps = append(tr.steps, step)
}

func (tr *trail) all() []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()

	return append([]string(nil), tr.steps...)
}

// transport returns a round tripper that records "transport" and answers 200 with no body.
func (tr *trail) transport() http.RoundTripper {
	return roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		tr.add("transport")

		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: r}, nil
	})
}

// roundTripperFunc adapts a function to an http.RoundTripper.
type roundTripperFunc func(r *http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// step is a middleware that records its label before passing the request on.
type step struct {
	trail *trail
	label string
}

func (s step) RoundTrip(r *http.Request, next http.RoundTripper) (*http.Response, error) {
	s.trail.add(s.label)

	return next.RoundTrip(r)
}

// orderedStep is a step that declares an order.
type orderedStep struct {
	step

	order int
}

func (s orderedStep) Order() int {
	return s.order
}

// pointerStep is a step with a pointer receiver, so a nil *pointerStep is a typed nil behind Middleware.
type pointerStep struct {
	step
}

func (s *pointerStep) RoundTrip(r *http.Request, next http.RoundTripper) (*http.Response, error) {
	return s.step.RoundTrip(r, next)
}

// send sends one request through rt and returns the response, failing the test on an error.
func send(t *testing.T, rt http.RoundTripper) *http.Response {
	t.Helper()

	resp, err := rt.RoundTrip(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.test/", nil))
	require.NoError(t, err)

	t.Cleanup(func() { _ = resp.Body.Close() })

	return resp
}

func TestChainRunsLowerOrdersOuter(t *testing.T) {
	t.Parallel()

	tr := &trail{}

	send(t, httpclient.Chain(tr.transport(),
		orderedStep{step{tr, "200"}, 200},
		orderedStep{step{tr, "10"}, 10},
		orderedStep{step{tr, "100"}, 100},
	))

	assert.Equal(t, []string{"10", "100", "200", "transport"}, tr.all())
}

func TestChainCountsAnUndeclaredOrderAsZero(t *testing.T) {
	t.Parallel()

	tr := &trail{}

	send(t, httpclient.Chain(tr.transport(),
		orderedStep{step{tr, "5"}, 5},
		step{tr, "undeclared"},
		orderedStep{step{tr, "-5"}, -5},
	))

	assert.Equal(t, []string{"-5", "undeclared", "5", "transport"}, tr.all())
}

func TestOrderedOverridesADeclaredOrder(t *testing.T) {
	t.Parallel()

	tr := &trail{}
	wrapped := httpclient.Ordered(1, orderedStep{step{tr, "declared 100"}, 100})

	send(t, httpclient.Chain(tr.transport(), orderedStep{step{tr, "50"}, 50}, wrapped))

	assert.Equal(t, 1, wrapped.Order())
	assert.Equal(t, []string{"declared 100", "50", "transport"}, tr.all())
}

func TestOrderedTwiceUnwrapsAndKeepsTheLastOrder(t *testing.T) {
	t.Parallel()

	tr := &trail{}

	send(t, httpclient.Chain(tr.transport(),
		httpclient.Ordered(7, httpclient.Ordered(3, step{tr, "7"})),
		orderedStep{step{tr, "5"}, 5},
	))

	assert.Equal(t, 7, httpclient.Ordered(7, httpclient.Ordered(3, step{tr, "x"})).Order())
	assert.Equal(t, []string{"5", "7", "transport"}, tr.all())
}

func TestChainRunsEqualOrdersInTheirGivenOrder(t *testing.T) {
	t.Parallel()

	tr := &trail{}

	send(t, httpclient.Chain(tr.transport(), step{tr, "a"}, step{tr, "b"}, orderedStep{step{tr, "c"}, 0}))

	assert.Equal(t, []string{"a", "b", "c", "transport"}, tr.all())
}

func TestChainWithoutMiddlewareReturnsTheTransport(t *testing.T) {
	t.Parallel()

	rt := &http.Transport{}

	assert.Same(t, rt, httpclient.Chain(rt))
	assert.Same(t, rt, httpclient.Chain(rt, nil, (*pointerStep)(nil)))
}

func TestChainLeavesOutAbsentMiddleware(t *testing.T) {
	t.Parallel()

	tests := map[string]httpclient.Middleware{
		"nil":                    nil,
		"nil pointer":            (*pointerStep)(nil),
		"nil func":               httpclient.MiddlewareFunc(nil),
		"nil decorator":          httpclient.Decorator(nil),
		"Ordered nil":            httpclient.Ordered(10, nil),
		"Ordered nil pointer":    httpclient.Ordered(10, (*pointerStep)(nil)),
		"Ordered twice nil func": httpclient.Ordered(5, httpclient.Ordered(10, httpclient.MiddlewareFunc(nil))),
		"Ordered nil decorator":  httpclient.Ordered(5, httpclient.Decorator(nil)),
	}

	for name, absent := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			tr := &trail{}

			resp := send(
				t,
				httpclient.Chain(tr.transport(), step{tr, "kept"}, absent, &pointerStep{step{tr, "pointer"}}),
			)

			assert.Equal(t, http.StatusOK, resp.StatusCode)
			assert.Equal(t, []string{"kept", "pointer", "transport"}, tr.all())
		})
	}
}

func TestChainShortCircuits(t *testing.T) {
	t.Parallel()

	tr := &trail{}
	deny := httpclient.MiddlewareFunc(func(r *http.Request, _ http.RoundTripper) (*http.Response, error) {
		tr.add("deny")

		return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody, Request: r}, nil
	})

	var dials atomic.Int32

	srv := server(t, http.NotFoundHandler())
	transport := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.Add(1)

		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}

	c := &http.Client{Transport: httpclient.Chain(transport, httpclient.Ordered(-1, deny), step{tr, "later"})}

	status, _ := get(t, c, srv.URL)

	assert.Equal(t, http.StatusForbidden, status)
	assert.Equal(t, []string{"deny"}, tr.all())
	assert.Zero(t, dials.Load(), "no connection made")
}

func TestChainBuildsEachNextOnce(t *testing.T) {
	t.Parallel()

	var (
		mu   sync.Mutex
		seen []http.RoundTripper
	)

	record := httpclient.MiddlewareFunc(func(r *http.Request, next http.RoundTripper) (*http.Response, error) {
		mu.Lock()

		seen = append(seen, next)
		mu.Unlock()

		return next.RoundTrip(r)
	})
	inner := httpclient.Ordered(1, httpclient.MiddlewareFunc(
		func(r *http.Request, next http.RoundTripper) (*http.Response, error) { return next.RoundTrip(r) },
	))

	rt := httpclient.Chain((&trail{}).transport(), record, inner)

	var wg sync.WaitGroup

	for range 50 {
		wg.Go(func() { send(t, rt) })
	}

	wg.Wait()

	require.Len(t, seen, 50)

	for _, next := range seen[1:] {
		assert.Same(t, seen[0], next)
	}
}

// countingDecorator returns a Decorator that counts its calls in calls, wrapping next in a round tripper that counts
// the requests it passes on in requests.
func countingDecorator(calls, requests *atomic.Int32) httpclient.Decorator {
	return func(next http.RoundTripper) http.RoundTripper {
		calls.Add(1)

		return roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			requests.Add(1)

			return next.RoundTrip(r)
		})
	}
}

func TestDecoratorIsCalledOnceByChain(t *testing.T) {
	t.Parallel()

	for name, wrap := range map[string]func(httpclient.Decorator) httpclient.Middleware{
		"bare":       func(d httpclient.Decorator) httpclient.Middleware { return d },
		"by Ordered": func(d httpclient.Decorator) httpclient.Middleware { return httpclient.Ordered(5, d) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var calls, requests atomic.Int32

			tr := &trail{}
			rt := httpclient.Chain(tr.transport(), step{tr, "outer"}, wrap(countingDecorator(&calls, &requests)))

			var wg sync.WaitGroup

			for range 100 {
				wg.Go(func() { send(t, rt) })
			}

			wg.Wait()

			assert.Equal(t, int32(1), calls.Load())
			assert.Equal(t, int32(100), requests.Load())
			assert.Len(t, tr.all(), 200, "every request passed through the outer step and the transport")
		})
	}
}

func TestDecoratorKeepsItsPlaceInTheChain(t *testing.T) {
	t.Parallel()

	tr := &trail{}
	decorator := httpclient.Decorator(func(next http.RoundTripper) http.RoundTripper {
		return roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			tr.add("decorator")

			return next.RoundTrip(r)
		})
	})

	send(t, httpclient.Chain(tr.transport(),
		orderedStep{step{tr, "10"}, 10},
		httpclient.Ordered(5, decorator),
		orderedStep{step{tr, "1"}, 1},
	))

	assert.Equal(t, []string{"1", "decorator", "10", "transport"}, tr.all())
}

func TestDecoratorRoundTripWorksOutsideChain(t *testing.T) {
	t.Parallel()

	var calls, requests atomic.Int32

	tr := &trail{}
	d := countingDecorator(&calls, &requests)

	for range 3 {
		resp, err := d.RoundTrip(
			httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.test/", nil),
			tr.transport(),
		)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}

	assert.Equal(t, int32(3), calls.Load(), "wraps on every call")
	assert.Equal(t, int32(3), requests.Load())
	assert.Equal(t, []string{"transport", "transport", "transport"}, tr.all())
}

// passThrough is a round tripper a Decorator returns, passing requests and CloseIdleConnections on to next, as
// ecosystem wrappers such as otelhttp's do.
type passThrough struct {
	next http.RoundTripper
}

func (p passThrough) RoundTrip(r *http.Request) (*http.Response, error) {
	return p.next.RoundTrip(r)
}

func (p passThrough) CloseIdleConnections() {
	if c, ok := p.next.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// reusesConnection sends a request to rawURL with c and reports whether it reused a connection.
func reusesConnection(t *testing.T, c *http.Client, rawURL string) bool {
	t.Helper()

	var reused atomic.Bool

	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { reused.Store(info.Reused) }}
	require.NoError(t, fetch(httptrace.WithClientTrace(t.Context(), trace), c, rawURL))

	return reused.Load()
}

func TestChainPassesCloseIdleConnectionsOn(t *testing.T) {
	t.Parallel()

	srv := server(t, ok)
	c := build(t, httpclient.Config{}, nil)
	c.Transport = httpclient.Chain(c.Transport,
		httpclient.MiddlewareFunc(func(r *http.Request, next http.RoundTripper) (*http.Response, error) {
			return next.RoundTrip(r)
		}),
		httpclient.Decorator(func(next http.RoundTripper) http.RoundTripper { return passThrough{next: next} }),
	)

	_, implements := c.Transport.(interface{ CloseIdleConnections() })
	require.True(t, implements)

	assert.False(t, reusesConnection(t, c, srv.URL), "the first request dials")
	assert.True(t, reusesConnection(t, c, srv.URL), "an idle connection is reused")

	c.CloseIdleConnections()

	assert.False(t, reusesConnection(t, c, srv.URL), "closed idle connections aren't reused")
}

func TestChainCloseIdleConnectionsWithoutACloser(t *testing.T) {
	t.Parallel()

	tr := &trail{}
	c := &http.Client{Transport: httpclient.Chain(tr.transport(), step{tr, "step"})}

	c.CloseIdleConnections()

	send(t, c.Transport)
	assert.Equal(t, []string{"step", "transport"}, tr.all())
}
