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
				recordError(span, cause, panicked, responseStatus(c, err))
			}

			return err
		}
	}
}

// recordError records cause on span, with panicked's stack when the error is a recovered panic, and sets the span's
// status to error when status is a 5xx.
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

// problemErrorer is an error that renders as the problem it returns, as echo.ProblemDetailsHTTPErrorHandler reads it.
type problemErrorer interface {
	error
	ProblemError() *echo.ProblemError
}

// responseStatus returns the status the client gets for err. Once the response is committed, that's the status
// already sent, whatever err says. Otherwise it's what echo.ProblemDetailsHTTPErrorHandler renders: an
// *echo.ProblemError's status, then a ProblemErrorer's, then the error's own status code, with 500 for none.
func responseStatus(c *echo.Context, err error) int {
	resp, status := echo.ResolveResponseStatus(c.Response(), err)

	if resp != nil && resp.Committed {
		return status
	}

	problem, ok := problemOf(err)

	if !ok {
		return status
	}

	if problem == nil || problem.Status == 0 {
		return http.StatusInternalServerError
	}

	return problem.Status
}

// problemOf returns the problem err renders as, as echo.ProblemDetailsHTTPErrorHandler finds it: an *echo.ProblemError
// in its chain, else a ProblemErrorer's problem, which may be nil. It returns false when err is neither.
func problemOf(err error) (*echo.ProblemError, bool) {
	if pe, ok := errors.AsType[*echo.ProblemError](err); ok {
		return pe, true
	}

	if pe, ok := errors.AsType[problemErrorer](err); ok {
		return pe.ProblemError(), true
	}

	return nil, false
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
