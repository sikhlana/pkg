package httprouter_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver/requestinfo"
)

func TestSpanIsNamedAfterTheMatchedRoute(t *testing.T) {
	t.Parallel()

	span := traced(t, router(t, plain(), get("/users/:id", "user")), request(t, http.MethodGet, "/users/42", ""))

	assert.Equal(t, "GET /users/:id", span.Name())
	assert.Equal(t, "/users/:id", routeOf(span))
	assert.Equal(t, codes.Unset, span.Status().Code)
	assert.Empty(t, span.Events())
}

func TestSpanRecordsAServerError(t *testing.T) {
	t.Parallel()

	e := router(t, plain(), failing("/fail", errors.New("db password rejected")))
	span := traced(t, e, request(t, http.MethodGet, "/fail", ""))

	assert.Equal(t, codes.Error, span.Status().Code)
	require.Len(t, span.Events(), 1)
	assert.Equal(t, "db password rejected", attr(span.Events()[0].Attributes, semconv.ExceptionMessageKey))
}

func TestSpanRecordsAPanicWithItsStack(t *testing.T) {
	t.Parallel()

	span := traced(t, router(t, plain(), panicking("/boom", "boom")), request(t, http.MethodGet, "/boom", ""))

	assert.Equal(t, codes.Error, span.Status().Code)
	require.Len(t, span.Events(), 1)
	assert.Equal(t, "boom", attr(span.Events()[0].Attributes, semconv.ExceptionMessageKey))
	assert.Contains(t, attr(span.Events()[0].Attributes, semconv.ExceptionStacktraceKey), "goroutine")
}

func TestSpanRecordsAClientErrorWithoutErrorStatus(t *testing.T) {
	t.Parallel()

	e := router(t, plain(), failing("/missing", echo.NewHTTPError(http.StatusNotFound, "no such user")))
	span := traced(t, e, request(t, http.MethodGet, "/missing", ""))

	assert.Equal(t, codes.Unset, span.Status().Code)
	assert.Len(t, span.Events(), 1)
}

func TestSpanKeepsItsNameWhenNoRouteMatches(t *testing.T) {
	t.Parallel()

	catchAll := route{method: echo.RouteNotFound, path: "/*", h: func(c *echo.Context) error {
		return c.NoContent(http.StatusNotFound)
	}}

	tests := []struct {
		name     string
		handlers []httprouter.Handler
		req      func(t *testing.T) *http.Request
		status   int
	}{
		{
			name:     "unknown path",
			handlers: []httprouter.Handler{get("/users", "users")},
			req:      func(t *testing.T) *http.Request { return request(t, http.MethodGet, "/nowhere", "") },
			status:   http.StatusNotFound,
		},
		{
			name:     "method not allowed",
			handlers: []httprouter.Handler{get("/users", "users")},
			req:      func(t *testing.T) *http.Request { return request(t, http.MethodPost, "/users", "") },
			status:   http.StatusMethodNotAllowed,
		},
		{
			name:     "not-found route",
			handlers: []httprouter.Handler{get("/users", "users"), catchAll},
			req:      func(t *testing.T) *http.Request { return request(t, http.MethodGet, "/nowhere", "") },
			status:   http.StatusNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var status int

			span := tracedWith(t, router(t, plain(), tt.handlers...), tt.req(t), &status)

			assert.Equal(t, tt.status, status)
			assert.Equal(t, "request", span.Name())
			assert.Empty(t, routeOf(span))
		})
	}
}

func TestSpanIsntCreatedWithoutOne(t *testing.T) {
	t.Parallel()

	var traced bool

	probe := route{method: http.MethodGet, path: "/probe", h: func(c *echo.Context) error {
		traced = trace.SpanFromContext(c.Request().Context()).SpanContext().IsValid()

		return c.NoContent(http.StatusOK)
	}}

	w := do(router(t, plain(), probe), request(t, http.MethodGet, "/probe", ""))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.False(t, traced)
}

func TestSpanNameSurvivesOtelhttp(t *testing.T) {
	t.Parallel()

	spans := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))

	h := otelhttp.NewHandler(router(t, plain(), get("/users/:id", "user")), "server", otelhttp.WithTracerProvider(tp))

	assert.Equal(t, http.StatusOK, do(h, request(t, http.MethodGet, "/users/42", "")).Code)

	ended := spans.Ended()
	require.Len(t, ended, 1)
	assert.Equal(t, "GET /users/:id", ended[0].Name())
	assert.Equal(t, "/users/:id", routeOf(ended[0]))
}

func TestOtelhttpNamesAMethodNotAllowedFromEchosPattern(t *testing.T) {
	t.Parallel()

	spans := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))

	h := otelhttp.NewHandler(router(t, plain(), get("/users", "users")), "server", otelhttp.WithTracerProvider(tp))

	assert.Equal(t, http.StatusMethodNotAllowed, do(h, request(t, http.MethodPost, "/users", "")).Code)

	ended := spans.Ended()
	require.Len(t, ended, 1)
	assert.Equal(t, "POST /users", ended[0].Name())
	assert.Empty(t, routeOf(ended[0]))
	assert.Equal(t, codes.Unset, ended[0].Status().Code)
}

func TestRouteReachesTheServerMetrics(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		sampler sdktrace.Sampler
		method  string
		target  string
		copied  bool
		want    string
	}{
		{name: "matched route", sampler: sdktrace.AlwaysSample(), target: "/users/42", want: "/users/:id"},
		{
			name:    "request copied ahead of the router",
			sampler: sdktrace.AlwaysSample(),
			target:  "/users/42",
			copied:  true,
			want:    "/users/:id",
		},
		{
			name:    "unsampled request copied ahead of the router",
			sampler: sdktrace.NeverSample(),
			target:  "/users/42",
			copied:  true,
			want:    "/users/:id",
		},
		{name: "unknown path", sampler: sdktrace.AlwaysSample(), target: "/orders/7", want: ""},
		{
			name:    "method not allowed",
			sampler: sdktrace.AlwaysSample(),
			method:  http.MethodPost,
			target:  "/users/42",
			want:    "/users/:id",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var inner http.Handler = router(t, plain(), get("/users/:id", "user"))

			if tt.copied {
				// As server middleware that adds a context value does, hiding the req.Pattern Echo sets on its copy.
				next := inner
				inner = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					next.ServeHTTP(w, r.WithContext(r.Context()))
				})
			}

			reader := sdkmetric.NewManualReader()
			h := otelhttp.NewHandler(inner, "server",
				otelhttp.WithTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSampler(tt.sampler))),
				otelhttp.WithMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))),
				otelhttp.WithPropagators(propagation.TraceContext{}),
			)

			do(h, request(t, cmp.Or(tt.method, http.MethodGet), tt.target, ""))

			route, found := durationRoute(t, reader)
			require.True(t, found, "http.server.request.duration recorded")
			assert.Equal(t, tt.want, route)
		})
	}
}

// durationRoute returns the http.route of the one http.server.request.duration data point reader collects, "" when
// it has none, and whether there is such a data point.
func durationRoute(t *testing.T, reader *sdkmetric.ManualReader) (string, bool) {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, reader.Collect(t.Context(), &rm))

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "http.server.request.duration" {
				continue
			}

			hist, isHistogram := m.Data.(metricdata.Histogram[float64])
			require.True(t, isHistogram)
			require.Len(t, hist.DataPoints, 1)

			route, _ := hist.DataPoints[0].Attributes.Value(semconv.HTTPRouteKey)

			return route.AsString(), true
		}
	}

	return "", false
}

// traced serves req with h inside a recording span named "request", and returns the span once it has ended.
func traced(t *testing.T, h http.Handler, req *http.Request) sdktrace.ReadOnlySpan {
	t.Helper()

	var status int

	return tracedWith(t, h, req, &status)
}

// tracedWith is traced, also storing the response's status in status.
func tracedWith(t *testing.T, h http.Handler, req *http.Request, status *int) sdktrace.ReadOnlySpan {
	t.Helper()

	spans := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))

	ctx, span := tp.Tracer("test").Start(req.Context(), "request")
	*status = do(h, req.WithContext(ctx)).Code

	span.End()

	ended := spans.Ended()
	require.Len(t, ended, 1)

	return ended[0]
}

// routeOf returns span's http.route attribute, or "" when it has none.
func routeOf(span sdktrace.ReadOnlySpan) string {
	return attr(span.Attributes(), semconv.HTTPRouteKey)
}

// attr returns the value of key in attrs as a string, or "" when it's absent.
func attr(attrs []attribute.KeyValue, key attribute.Key) string {
	for _, a := range attrs {
		if a.Key == key {
			return a.Value.String()
		}
	}

	return ""
}

// problemOnlyError is an error that renders through its ProblemError, without a StatusCode method of its own.
type problemOnlyError struct{}

func (problemOnlyError) Error() string {
	return "no such user"
}

func (problemOnlyError) ProblemError() *echo.ProblemError {
	return &echo.ProblemError{Status: http.StatusNotFound, Title: "Not Found"}
}

func TestSpanTakesTheStatusFromAProblemErrorer(t *testing.T) {
	t.Parallel()

	var status int

	span := tracedWith(
		t,
		router(t, plain(), failing("/user", problemOnlyError{})),
		request(t, http.MethodGet, "/user", ""),
		&status,
	)

	assert.Equal(t, http.StatusNotFound, status)
	assert.Equal(t, codes.Unset, span.Status().Code)
	assert.Len(t, span.Events(), 1)
}

func TestSpanKeepsACommittedStatus(t *testing.T) {
	t.Parallel()

	late := route{method: http.MethodGet, path: "/stream", h: func(c *echo.Context) error {
		if err := c.String(http.StatusOK, "partial"); err != nil {
			return err
		}

		return errors.New("stream broke")
	}}

	var status int

	span := tracedWith(t, router(t, plain(), late), request(t, http.MethodGet, "/stream", ""), &status)

	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, codes.Unset, span.Status().Code)
	assert.Len(t, span.Events(), 1)
}

func TestErrorRenderingAsA5xxIsLogged(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		handler route
		target  string
		status  int
		want    record
	}{
		{
			name:    "a plain error",
			handler: failing("/users/:id", errors.New("db password rejected")),
			target:  "/users/42",
			status:  http.StatusInternalServerError,
			want:    failed("/users/:id", "500", "db password rejected"),
		},
		{
			name: "a chosen status with a hidden cause",
			handler: failing(
				"/search",
				echo.NewHTTPError(http.StatusServiceUnavailable, "search is down").
					Wrap(errors.New("connection refused")),
			),
			target: "/search",
			status: http.StatusServiceUnavailable,
			want:   failed("/search", "503", "code=503, message=search is down, err=connection refused"),
		},
		{
			name: "the router's own timeout",
			handler: route{method: http.MethodGet, path: "/slow", h: func(c *echo.Context) error {
				<-c.Request().Context().Done()

				return c.Request().Context().Err()
			}},
			target: "/slow",
			status: http.StatusServiceUnavailable,
			want:   failed("/slow", "503", "code=503, message=Service Unavailable, err=context deadline exceeded"),
		},
		{
			name: "a failing not-found handler",
			handler: route{method: echo.RouteNotFound, path: "/*", h: func(*echo.Context) error {
				return errors.New("reading the not-found page")
			}},
			target: "/nowhere",
			status: http.StatusInternalServerError,
			want:   failed("", "500", "reading the not-found page"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			spec := plain()
			spec.ContextTimeout = 20 * time.Millisecond

			rec := newRecorder()
			w := do(logging(t, rec, spec, tt.handler), request(t, http.MethodGet, tt.target, ""))

			assert.Equal(t, tt.status, w.Code)
			assert.Equal(t, []record{tt.want}, rec.failures())
		})
	}
}

func TestErrorIsLoggedWithItsRequestsContext(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	e := logging(t, rec, plain(), failing("/fail", errors.New("db password rejected")))
	span := traced(t, e, request(t, http.MethodGet, "/fail", ""))

	failures := rec.failures()
	require.Len(t, failures, 1)
	assert.Equal(t, "http request failed", failures[0].Message)
	assert.Equal(t, span.SpanContext().TraceID().String(), failures[0].TraceID)
}

func TestNilPointerErrorIsLogged(t *testing.T) {
	t.Parallel()

	var check *rowError

	rec := newRecorder()
	e := logging(t, rec, plain(), failing("/orders", check))

	var w *httptest.ResponseRecorder

	require.NotPanics(t, func() { w = do(e, request(t, http.MethodGet, "/orders", "")) })
	requireProblem(t, w, http.StatusInternalServerError)
	assert.Equal(t, []record{failed("/orders", "500", "<nil>")}, rec.failures())
}

func TestClientErrorIsntLogged(t *testing.T) {
	t.Parallel()

	missing := failing("/missing", echo.NewHTTPError(http.StatusNotFound, "no such user"))

	for _, target := range []string{"/missing", "/nowhere"} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			rec := newRecorder()
			w := do(logging(t, rec, plain(), missing), request(t, http.MethodGet, target, ""))

			assert.Equal(t, http.StatusNotFound, w.Code)
			assert.Empty(t, rec.failures())
		})
	}
}

func TestPanicIsLoggedOnceNamingItsRequest(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		handler      route
		target       string
		disconnected bool
		status       int
		want         map[string]string
	}{
		{
			name:    "a panicking handler",
			handler: panicking("/users/:id", "boom"),
			target:  "/users/42",
			status:  http.StatusInternalServerError,
			want: map[string]string{
				"server": "api",
				"method": http.MethodGet,
				"route":  "/users/:id",
				"error":  "boom",
			},
		},
		{
			name:    "a panic with a client error",
			handler: panicking("/users/:id", echo.NewHTTPError(http.StatusNotFound, "no such user")),
			target:  "/users/42",
			status:  http.StatusNotFound,
			want: map[string]string{
				"server": "api",
				"method": http.MethodGet,
				"route":  "/users/:id",
				"error":  "code=404, message=no such user",
			},
		},
		{
			name:         "a panic after a disconnect",
			handler:      panicking("/users/:id", "boom"),
			target:       "/users/42",
			disconnected: true,
			status:       http.StatusInternalServerError,
			want: map[string]string{
				"server": "api",
				"method": http.MethodGet,
				"route":  "/users/:id",
				"error":  "boom",
			},
		},
		{
			name:    "a panicking not-found handler",
			handler: route{method: echo.RouteNotFound, path: "/*", h: func(*echo.Context) error { panic("boom") }},
			target:  "/nowhere",
			status:  http.StatusInternalServerError,
			want:    map[string]string{"server": "api", "method": http.MethodGet, "error": "boom"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := request(t, http.MethodGet, tt.target, "")

			if tt.disconnected {
				req = disconnected(req)
			}

			rec := newRecorder()
			w := do(logging(t, rec, plain(), tt.handler), req)

			assert.Equal(t, tt.status, w.Code)

			failures := rec.failures()
			require.Len(t, failures, 1)
			assert.Equal(t, "http handler panicked", failures[0].Message)
			assert.Contains(t, failures[0].Attrs["stack"], "goroutine")

			delete(failures[0].Attrs, "stack")
			assert.Equal(t, tt.want, failures[0].Attrs)
		})
	}
}

func TestErrorAfterTheResponseWasSentIsLogged(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	w := do(
		logging(t, rec, plain(), partial("/report", errors.New("reading rows"))),
		request(t, http.MethodGet, "/report", ""),
	)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, []record{failed("/report", "200", "reading rows")}, rec.failures())
}

func TestClientErrorAMiddlewareRenderedIsntLogged(t *testing.T) {
	t.Parallel()

	missing := failing("/missing", echo.NewHTTPError(http.StatusNotFound, "no such user"))
	missing.mws = []echo.MiddlewareFunc{func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			err := next(c)
			c.Echo().HTTPErrorHandler(c, err)

			return err
		}
	}}

	rec := newRecorder()
	w := do(logging(t, rec, plain(), missing), request(t, http.MethodGet, "/missing", ""))

	requireProblem(t, w, http.StatusNotFound)
	assert.Empty(t, rec.failures())
}

func TestErrorOnceTheRequestsContextEnded(t *testing.T) {
	t.Parallel()

	query := route{method: http.MethodGet, path: "/users", h: func(c *echo.Context) error {
		return fmt.Errorf("querying users: %w", c.Request().Context().Err())
	}}

	tests := []struct {
		name    string
		handler route
		target  string
		end     func(req *http.Request) *http.Request
		want    []record
	}{
		{name: "a cancelled query", handler: query, target: "/users", end: disconnected},
		{
			name:    "a real failure after the client left",
			handler: failing("/export", errors.New("disk full")),
			target:  "/export",
			end:     disconnected,
			want:    []record{failed("/export", "500", "disk full")},
		},
		{
			name:    "a deadline set ahead of the router",
			handler: query,
			target:  "/users",
			end:     expired,
			want: []record{failed("/users", "503",
				"code=503, message=Service Unavailable, err=querying users: context deadline exceeded")},
		},
		{
			name:    "a deadline set ahead of the router, part-way through a response",
			handler: partial("/report", errors.New("reading rows")),
			target:  "/report",
			end:     expired,
			want:    []record{failed("/report", "200", "reading rows")},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := newRecorder()
			do(logging(t, rec, plain(), tt.handler), tt.end(request(t, http.MethodGet, tt.target, "")))

			assert.Equal(t, tt.want, rec.failures())
		})
	}
}

func TestSpanRecordsAnErrorADisconnectCaused(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	e := logging(t, rec, plain(), failing("/users", context.Canceled))
	span := traced(t, e, disconnected(request(t, http.MethodGet, "/users", "")))

	assert.Empty(t, rec.failures())
	assert.Equal(t, codes.Error, span.Status().Code)
	require.Len(t, span.Events(), 1)
	assert.Equal(t, "context canceled", attr(span.Events()[0].Attributes, semconv.ExceptionMessageKey))
}

// partial is a Handler serving GET path with a handler that sends a 200 and part of its body, then returns err.
func partial(path string, err error) route {
	return route{method: http.MethodGet, path: path, h: func(c *echo.Context) error {
		if werr := c.String(http.StatusOK, "partial"); werr != nil {
			return werr
		}

		return err
	}}
}

// failed is the record of a GET that failed with text on the server api, matching route, or no route for "", its
// client receiving status.
func failed(route, status, text string) record {
	attrs := map[string]string{"server": "api", "method": http.MethodGet, "status": status, "error": text}

	if route != "" {
		attrs["route"] = route
	}

	return record{Level: slog.LevelError, Message: "http request failed", Attrs: attrs}
}

// rowError is an error whose Error panics on a nil pointer, which a check returning *rowError leaves in a handler's
// error when it passes. Its receiver is a value, so the panic is Go's own check rather than the memory fault that broken
// avoids.
type rowError struct {
	row string
}

func (e rowError) Error() string {
	return "invalid row " + e.row
}

// logging builds a router named api for spec and handler that logs to rec.
func logging(t *testing.T, rec *recorder, spec httprouter.Spec, handler httprouter.Handler) *echo.Echo {
	t.Helper()

	return build(t, spec, slog.New(rec), []httprouter.Handler{handler}, httprouter.WithName("api"))
}

// disconnected returns req with its context cancelled, as net/http leaves it once the client has gone.
func disconnected(req *http.Request) *http.Request {
	ctx, cancel := context.WithCancel(req.Context())
	cancel()

	return req.WithContext(ctx)
}

// expired returns req with a deadline that has passed, as middleware ahead of the router sets one.
func expired(req *http.Request) *http.Request {
	ctx, cancel := context.WithDeadline(req.Context(), time.Now())
	defer cancel()

	return req.WithContext(ctx)
}

func TestTheMatchedRouteReachesTheRequestsInfo(t *testing.T) {
	t.Parallel()

	small := plain()
	small.Settings.BodyLimit = 4

	files := httprouter.Mount("/files", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	tests := []struct {
		name    string
		spec    httprouter.Spec
		handler httprouter.Handler
		req     *http.Request
		status  int
		route   requestinfo.Route
	}{
		{
			name:    "path values in the route's order",
			spec:    plain(),
			handler: get("/users/:id/posts/:post", "post"),
			req:     request(t, http.MethodGet, "/users/42/posts/7", ""),
			status:  http.StatusOK,
			route: requestinfo.Route{
				Template: "/users/:id/posts/:post",
				Values:   []requestinfo.Value{{Name: "id", Value: "42"}, {Name: "post", Value: "7"}},
			},
		},
		{
			name:    "no path values",
			spec:    plain(),
			handler: get("/users", "users"),
			req:     request(t, http.MethodGet, "/users", ""),
			status:  http.StatusOK,
			route:   requestinfo.Route{Template: "/users", Values: []requestinfo.Value{}},
		},
		{
			name:    "a request the router rejects",
			spec:    small,
			handler: route{method: http.MethodPost, path: "/users/:id", h: text("never")},
			req:     request(t, http.MethodPost, "/users/42", "too long"),
			status:  http.StatusRequestEntityTooLarge,
			route: requestinfo.Route{
				Template: "/users/:id",
				Values:   []requestinfo.Value{{Name: "id", Value: "42"}},
			},
		},
		{
			name:    "a mounted handler",
			spec:    plain(),
			handler: files,
			req:     request(t, http.MethodGet, "/files/a/b", ""),
			status:  http.StatusOK,
			route: requestinfo.Route{
				Template: "/files/*",
				Values:   []requestinfo.Value{{Name: "*", Value: "a/b"}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			info, w := informed(router(t, tt.spec, tt.handler), tt.req)

			route, routed := info.Route()

			assert.Equal(t, tt.status, w.Code)
			assert.True(t, routed)
			assert.Equal(t, tt.route, route)
		})
	}
}

func TestNoRouteReachesTheRequestsInfoWhenNoneMatches(t *testing.T) {
	t.Parallel()

	catchAll := route{method: echo.RouteNotFound, path: "/missing/*", h: func(c *echo.Context) error {
		return c.NoContent(http.StatusNotFound)
	}}
	e := router(t, plain(), get("/users", "users"), catchAll)

	tests := []struct {
		name   string
		req    *http.Request
		status int
	}{
		{"a method not allowed", request(t, http.MethodPost, "/users", ""), http.StatusMethodNotAllowed},
		{"an unknown path", request(t, http.MethodGet, "/nowhere", ""), http.StatusNotFound},
		{"a not-found route", request(t, http.MethodGet, "/missing/page", ""), http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			info, w := informed(e, tt.req)
			_, routed := info.Route()

			assert.Equal(t, tt.status, w.Code)
			assert.False(t, routed)
		})
	}
}

// Echo reuses a context, and the slice holding its path values, for the next request.
func TestTheRequestsInfoKeepsItsPathValues(t *testing.T) {
	t.Parallel()

	e := router(t, plain(), get("/users/:id", "user"))

	first, _ := informed(e, request(t, http.MethodGet, "/users/42", ""))
	second, _ := informed(e, request(t, http.MethodGet, "/users/43", ""))

	later, _ := second.Route()
	assert.Equal(t, []requestinfo.Value{{Name: "id", Value: "43"}}, later.Values)

	earlier, _ := first.Route()
	assert.Equal(t, []requestinfo.Value{{Name: "id", Value: "42"}}, earlier.Values)
}

func TestTheRouteIsReportedBeforeAnythingElseRuns(t *testing.T) {
	t.Parallel()

	var template string

	e := router(t, plain(), route{
		method: http.MethodGet,
		path:   "/users/:id",
		h:      text("user"),
		mws: []echo.MiddlewareFunc{func(echo.HandlerFunc) echo.HandlerFunc {
			return func(c *echo.Context) error {
				info, ok := requestinfo.FromContext(c.Request().Context())

				if ok {
					route, _ := info.Route()
					template = route.Template
				}

				panic(http.ErrAbortHandler)
			}
		}},
	})

	assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
		informed(e, request(t, http.MethodGet, "/users/42", ""))
	})
	assert.Equal(t, "/users/:id", template)
}

// informed serves req with h with an Info on its context, and returns the Info and the recorded response.
func informed(h http.Handler, req *http.Request) (*requestinfo.Info, *httptest.ResponseRecorder) {
	info := new(requestinfo.Info)

	return info, do(h, req.WithContext(requestinfo.NewContext(req.Context(), info)))
}
