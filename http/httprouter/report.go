package httprouter

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

// report returns the router's first middleware after routing. It names the request's span after the matched route
// and records on it the error the rest of the chain returns, setting its status to error for a 5xx, then returns the
// error unchanged for the error handler to render. A panic Recover turned into an error is logged at Error with its
// stack. It starts no span: without a recording span in the request's context, only the panic log remains.
func report(logger *slog.Logger) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			req := c.Request()
			span := trace.SpanFromContext(req.Context())

			// Before next, so a request whose handler aborts with http.ErrAbortHandler, which Recover re-panics,
			// still carries its route.
			if span.IsRecording() {
				if route, ok := matchedRoute(c); ok {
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
				recordError(span, cause, panicked, echo.StatusCode(err))
			}

			return err
		}
	}
}

// recordError records cause on span, with panicked's stack when the error is a recovered panic, and sets the span's
// status to error when status, defaulting to 500 when zero, is a 5xx.
func recordError(span trace.Span, cause error, panicked *middleware.PanicStackError, status int) {
	if panicked != nil {
		span.RecordError(cause, trace.WithAttributes(semconv.ExceptionStacktrace(string(panicked.Stack))))
	} else {
		span.RecordError(cause)
	}

	if status == 0 {
		status = http.StatusInternalServerError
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
