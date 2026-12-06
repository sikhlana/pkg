package httprouter_test

import (
	"cmp"
	"errors"
	"net/http"
	"testing"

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
