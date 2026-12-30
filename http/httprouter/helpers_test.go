package httprouter_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver"
)

// record is one log record a recorder kept, with its attributes, those of the logger it came through included, as
// strings, and the trace its context carried, "" for none.
type record struct {
	Level   slog.Level
	Message string
	Attrs   map[string]string
	TraceID string
}

// recorder is a slog.Handler that keeps every record, for asserting what was logged.
type recorder struct {
	mu      *sync.Mutex
	records *[]record
	attrs   []slog.Attr
}

// newRecorder returns an empty recorder.
func newRecorder() *recorder {
	return &recorder{mu: &sync.Mutex{}, records: &[]record{}}
}

func (*recorder) Enabled(context.Context, slog.Level) bool {
	return true
}

func (r *recorder) Handle(ctx context.Context, rec slog.Record) error {
	attrs := make(map[string]string)

	for _, a := range r.attrs {
		attrs[a.Key] = a.Value.String()
	}

	rec.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.String()

		return true
	})

	var traceID string

	if sc := trace.SpanContextFromContext(ctx); sc.HasTraceID() {
		traceID = sc.TraceID().String()
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	*r.records = append(*r.records, record{Level: rec.Level, Message: rec.Message, Attrs: attrs, TraceID: traceID})

	return nil
}

func (r *recorder) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &recorder{mu: r.mu, records: r.records, attrs: slices.Concat(r.attrs, attrs)}
}

func (r *recorder) WithGroup(string) slog.Handler {
	return r
}

// failures returns the records logged at Error, oldest first.
func (r *recorder) failures() []record {
	r.mu.Lock()
	defer r.mu.Unlock()

	var failures []record

	for _, rec := range *r.records {
		if rec.Level == slog.LevelError {
			failures = append(failures, rec)
		}
	}

	return failures
}

// panicked returns the first record of a recovered panic, and whether there is one.
func (r *recorder) panicked() (record, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, rec := range *r.records {
		if rec.Message == "http handler panicked" {
			return rec, true
		}
	}

	return record{}, false
}

// problem is an RFC 9457 problem details body.
type problem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
	Code   string `json:"code"`
}

// route is a Handler that registers one route on its group, after adding mws to the group.
type route struct {
	method string
	path   string
	h      echo.HandlerFunc
	mws    []echo.MiddlewareFunc
}

func (r route) Register(g *echo.Group) {
	g.Use(r.mws...)
	g.Add(r.method, r.path, r.h)
}

// text returns an echo handler answering 200 with body.
func text(body string) echo.HandlerFunc {
	return func(c *echo.Context) error {
		return c.String(http.StatusOK, body)
	}
}

// get is a Handler serving GET path with body.
func get(path, body string) route {
	return route{method: http.MethodGet, path: path, h: text(body)}
}

// failing is a Handler serving GET path with a handler that returns err.
func failing(path string, err error) route {
	return route{method: http.MethodGet, path: path, h: func(*echo.Context) error { return err }}
}

// panicking is a Handler serving GET path with a handler that panics with v.
func panicking(path string, v any) route {
	return route{method: http.MethodGet, path: path, h: func(*echo.Context) error { panic(v) }}
}

// mark returns middleware that adds value to the response's X-Handler header before calling the rest of the chain.
func mark(value string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			c.Response().Header().Add("X-Handler", value)

			return next(c)
		}
	}
}

// realIP is a route at /ip that answers with c.RealIP().
func realIP() route {
	return route{method: http.MethodGet, path: "/ip", h: func(c *echo.Context) error {
		return c.String(http.StatusOK, c.RealIP())
	}}
}

// plain returns a Spec for a plaintext server on 127.0.0.1:0, with default settings.
func plain() httprouter.Spec {
	return httprouter.Spec{
		Config: httprouter.Config{Config: httpserver.Config{Host: "127.0.0.1", ShutdownTimeout: time.Second}},
	}
}

// build builds a router for spec and handlers through a Provider logging to logger, with opts.
func build(
	t *testing.T,
	spec httprouter.Spec,
	logger *slog.Logger,
	handlers []httprouter.Handler,
	opts ...httprouter.Option,
) *echo.Echo {
	t.Helper()

	e, err := httprouter.NewProvider(httprouter.ProviderParams{Logger: logger})(spec, handlers, opts...)
	require.NoError(t, err)

	return e
}

// router builds a router for spec and handlers that discards its logs.
func router(t *testing.T, spec httprouter.Spec, handlers ...httprouter.Handler) *echo.Echo {
	t.Helper()

	return build(t, spec, slog.New(slog.DiscardHandler), handlers)
}

// do serves req with h and returns the recorded response.
func do(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	return w
}

// request returns a request for method and target with body, carrying t's context.
func request(t *testing.T, method, target, body string) *http.Request {
	t.Helper()

	var r io.Reader

	if body != "" {
		r = strings.NewReader(body)
	}

	return httptest.NewRequestWithContext(t.Context(), method, target, r)
}

// requireProblem requires w to be a problem details response with status, and returns its body.
func requireProblem(t *testing.T, w *httptest.ResponseRecorder, status int) problem {
	t.Helper()

	require.Equal(t, status, w.Code)
	assert.Equal(t, echo.MIMEApplicationProblemJSON, w.Header().Get(echo.HeaderContentType))

	var p problem

	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &p))
	assert.Equal(t, status, p.Status)

	return p
}
