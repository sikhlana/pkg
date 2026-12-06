package httprouter

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

// report returns the router's first middleware after routing. It names the request's span after the matched route
// and records on it the error the rest of the chain returns, setting its status to error for a 5xx, then returns the
// error unchanged for the error handler to render. It adds the matched route to otelhttp's labeler, when the request
// carries one, so the server metrics carry it whether or not the span records. A panic Recover turned into an error is
// logged at Error with its stack. It starts no span: without a recording span in the request's context, only the
// panic log remains.
func report(logger *slog.Logger) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			req := c.Request()
			span := trace.SpanFromContext(req.Context())

			// Before next, so a request whose handler aborts with http.ErrAbortHandler, which Recover re-panics,
			// still carries its route.
			if route, ok := matchedRoute(c); ok {
				// The labeler lives in the context, so it reaches otelhttp even when middleware ahead of the router
				// copied the request, hiding the req.Pattern Echo sets on its copy.
				if labeler, labeled := otelhttp.LabelerFromContext(req.Context()); labeled {
					labeler.Add(semconv.HTTPRoute(route))
				}

				if span.IsRecording() {
					span.SetName(req.Method + " " + route)
					span.SetAttributes(semconv.HTTPRoute(route))
				}
			}

			err := next(c)
			if err == nil {
				return nil
			}

			cause := err
			panicked, isPanic := errors.AsType[*middleware.PanicStackError](err)

			if isPanic {
				cause = panicked.Err

				logger.LogAttrs(req.Context(), slog.LevelError, "http handler panicked",
					slog.String("error", cause.Error()),
					slog.String("stack", string(panicked.Stack)),
				)
			}

			if span.IsRecording() {
				recordError(span, cause, panicked, responseStatus(c, err))
			}

			return err
		}
	}
}

// recordError records cause, with the panic stack when there is one, on span, and marks the span an error for a 5xx.
func recordError(span trace.Span, cause error, panicked *middleware.PanicStackError, status int) {
	if panicked != nil {
		span.RecordError(cause, trace.WithAttributes(semconv.ExceptionStacktrace(string(panicked.Stack))))
	} else {
		span.RecordError(cause)
	}

	if status >= http.StatusInternalServerError {
		span.SetStatus(codes.Error, cause.Error())
	}
}

// matchedRoute returns the template of the route the request matched, and false when it matched none. Echo sets
// c.Path() for a method not allowed and a not-found route too, so the route info decides.
func matchedRoute(c *echo.Context) (string, bool) {
	info := c.RouteInfo()

	switch {
	case info.Name == echo.NotFoundRouteName, info.Name == echo.MethodNotAllowedRouteName:
		return "", false
	case info.Method == echo.RouteNotFound:
		return "", false
	default:
		return info.Path, true
	}
}
