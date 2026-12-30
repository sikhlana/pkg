package requestinfo_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpserver/requestinfo"
)

// report is what a middleware read from a request's Info.
type report struct {
	Route    requestinfo.Route
	HasRoute bool
	RPC      requestinfo.RPC
	HasRPC   bool
}

// recording is outermost middleware that puts an Info on each request's context, and hands it to read once the rest of
// the chain has returned.
type recording struct {
	read func(info *requestinfo.Info)
}

func (recording) Order() int {
	return -2000
}

func (m recording) ServeHTTP(w http.ResponseWriter, r *http.Request, next http.Handler) {
	info := new(requestinfo.Info)

	next.ServeHTTP(w, r.WithContext(requestinfo.NewContext(r.Context(), info)))
	m.read(info)
}

// copying is middleware that passes on a copy of the request, on a context of its own.
var copying = httpserver.MiddlewareFunc(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	next.ServeHTTP(w, r.Clone(ctx))
})

// answer serves one GET request with a real server running handler inside mws, and returns the response's status.
func answer(t *testing.T, handler http.HandlerFunc, mws ...httpserver.Middleware) int {
	t.Helper()

	s, err := httpserver.NewProvider(httpserver.ProviderParams{})(httpserver.Spec{
		Config:  httpserver.Config{Host: "127.0.0.1"},
		Handler: httpserver.Chain(handler, mws...),
	})
	require.NoError(t, err)
	require.NoError(t, s.Listen(t.Context()))

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- s.Serve(ctx) }()

	defer func() {
		cancel()
		assert.NoError(t, <-done)
	}()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+s.Addr().String()+"/", nil)
	require.NoError(t, err)

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	return resp.StatusCode
}

// recorded serves one request as answer does, with a middleware that copies the request between the one that records it
// and the handler, and returns what the outer one read.
func recorded(t *testing.T, handler http.HandlerFunc) report {
	t.Helper()

	reports := make(chan report, 1)

	status := answer(t, handler, copying, recording{read: func(info *requestinfo.Info) {
		var got report

		got.Route, got.HasRoute = info.Route()
		got.RPC, got.HasRPC = info.RPC()

		reports <- got
	}})
	require.Equal(t, http.StatusOK, status)

	return <-reports
}

func TestARouteReportedFromInside(t *testing.T) {
	t.Parallel()

	route := requestinfo.Route{Template: "/users/:id", Values: []requestinfo.Value{{Name: "id", Value: "42"}}}

	got := recorded(t, func(_ http.ResponseWriter, r *http.Request) {
		info, ok := requestinfo.FromContext(r.Context())

		if assert.True(t, ok) {
			info.SetRoute(route)
		}
	})

	assert.Equal(t, report{Route: route, HasRoute: true}, got)
}

func TestAnRPCReportedFromInside(t *testing.T) {
	t.Parallel()

	rpc := requestinfo.RPC{Procedure: "acme.v1.SitesService/Get", Code: "NOT_FOUND", Status: http.StatusNotFound}

	got := recorded(t, func(_ http.ResponseWriter, r *http.Request) {
		info, ok := requestinfo.FromContext(r.Context())

		if assert.True(t, ok) {
			info.SetRPC(rpc)
		}
	})

	assert.Equal(t, report{RPC: rpc, HasRPC: true}, got)
}

func TestNothingReported(t *testing.T) {
	t.Parallel()

	assert.Equal(t, report{}, recorded(t, func(http.ResponseWriter, *http.Request) {}))
}

func TestALaterReportReplacesAnEarlierOne(t *testing.T) {
	t.Parallel()

	got := recorded(t, func(_ http.ResponseWriter, r *http.Request) {
		info, ok := requestinfo.FromContext(r.Context())

		if !assert.True(t, ok) {
			return
		}

		info.SetRoute(requestinfo.Route{
			Template: "/files/*",
			Values:   []requestinfo.Value{{Name: "*", Value: "a/b"}},
		})
		info.SetRPC(requestinfo.RPC{Procedure: "acme.v1.SitesService/Get"})

		info.SetRoute(requestinfo.Route{Template: "/files"})
		info.SetRPC(requestinfo.RPC{Procedure: "acme.v1.SitesService/Get", Code: "OK", Status: http.StatusOK})
	})

	assert.Equal(t, report{
		Route:    requestinfo.Route{Template: "/files"},
		HasRoute: true,
		RPC:      requestinfo.RPC{Procedure: "acme.v1.SitesService/Get", Code: "OK", Status: http.StatusOK},
		HasRPC:   true,
	}, got)
}

// Under -race, it fails if a report and a read aren't synchronised: nothing else orders the two goroutines.
func TestAHandlerStillRunningReportsWhileTheInfoIsRead(t *testing.T) {
	t.Parallel()

	timeout := httpserver.MiddlewareFunc(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		http.TimeoutHandler(next, 10*time.Millisecond, "").ServeHTTP(w, r)
	})

	status := answer(t, func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()

		info, ok := requestinfo.FromContext(r.Context())

		if assert.True(t, ok) {
			info.SetRoute(requestinfo.Route{Template: "/slow"})
			info.SetRPC(requestinfo.RPC{Procedure: "acme.v1.SitesService/Slow"})
		}
	}, timeout, recording{read: func(info *requestinfo.Info) {
		assert.Eventually(t, func() bool {
			route, routed := info.Route()
			rpc, called := info.RPC()

			return routed && route.Template == "/slow" && called && rpc.Procedure == "acme.v1.SitesService/Slow"
		}, 5*time.Second, time.Millisecond)
	}})

	assert.Equal(t, http.StatusServiceUnavailable, status)
}

func TestNoInfoUnlessAMiddlewareAddsOne(t *testing.T) {
	t.Parallel()

	found := make(chan bool, 1)

	status := answer(t, func(w http.ResponseWriter, r *http.Request) {
		_, ok := requestinfo.FromContext(r.Context())

		found <- ok

		w.WriteHeader(http.StatusNoContent)
	}, copying)

	assert.False(t, <-found)
	assert.Equal(t, http.StatusNoContent, status)
}
