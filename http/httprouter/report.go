package httprouter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"go.saifmahmud.name/pkg/http/httpproblem"
	"go.saifmahmud.name/pkg/http/httpserver/requestinfo"
)

// report returns the router's first middleware after routing. It names the request's span after the matched route
// and records on it the error the rest of the chain returns, setting its status to error for a 5xx, then returns the
// error unchanged for the error handler to render. It adds the matched route to otelhttp's labeler, when the request
// carries one, so the server metrics carry it whether or not the span records. It starts no span. It reports the route,
// with its path values, to the requestinfo.Info the request carries, if any, for middleware outside the router.
//
// Whether or not the span records, it logs one record at Error, naming the method and the matched route, for a panic
// Recover turned into an error, with its stack, and for any other error that renders as a 5xx, with the status the
// client gets, even one returned after the response was sent. An error the client's disconnect caused, as disconnected
// tells it, isn't logged.
func report(logger *slog.Logger) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			req := c.Request()
			span := trace.SpanFromContext(req.Context())

			// Before next, so a request whose handler aborts with http.ErrAbortHandler, which Recover re-panics,
			// still carries its route.
			route, matched := matchedRoute(c)

			if matched {
				nameRoute(req, span, route)
				reportRoute(c, route)
			}

			err := next(c)
			if err == nil {
				return nil
			}

			rendered := httpproblem.From(req, renderable(err)).Status
			status, committed := responseStatus(c, rendered)

			cause := err
			panicked, isPanic := errors.AsType[*middleware.PanicStackError](err)

			switch {
			case isPanic:
				cause = panicked.Err

				logger.LogAttrs(
					req.Context(),
					slog.LevelError,
					"http handler panicked",
					requestAttrs(req, route, matched,
						slog.String("error", cause.Error()),
						slog.String("stack", string(panicked.Stack)),
					)...)
			case rendered >= http.StatusInternalServerError && !disconnected(req.Context(), err, committed):
				// Through fmt, since this runs outside Recover: a handler can return a nil pointer as its error, and
				// where calling its Error would panic, fmt gives "<nil>".
				logger.LogAttrs(req.Context(), slog.LevelError, "http request failed", requestAttrs(req, route, matched,
					slog.Int("status", status),
					slog.String("error", fmt.Sprint(err)),
				)...)
			}

			if span.IsRecording() {
				recordError(span, cause, panicked, status)
			}

			return err
		}
	}
}

// nameRoute names span, when it records, after the route req matched, and adds the route to otelhttp's labeler, when req
// carries one.
func nameRoute(req *http.Request, span trace.Span, route string) {
	// The labeler lives in the context, so it reaches otelhttp even when middleware ahead of the router copied the
	// request, hiding the req.Pattern Echo sets on its copy.
	if labeler, labeled := otelhttp.LabelerFromContext(req.Context()); labeled {
		labeler.Add(semconv.HTTPRoute(route))
	}

	if span.IsRecording() {
		span.SetName(req.Method + " " + route)
		span.SetAttributes(semconv.HTTPRoute(route))
	}
}

// reportRoute reports the route c's request matched to the Info the request carries, if any.
func reportRoute(c *echo.Context, route string) {
	info, ok := requestinfo.FromContext(c.Request().Context())

	if !ok {
		return
	}

	// A copy, since Echo reuses its slice for the next request, which can come before the Info is read.
	params := c.PathValues()
	values := make([]requestinfo.Value, len(params))

	for i, param := range params {
		values[i] = requestinfo.Value(param)
	}

	info.SetRoute(requestinfo.Route{Template: route, Values: values})
}

// requestAttrs returns the attributes of a record about req: its method, the route it matched, if any, and more.
func requestAttrs(req *http.Request, route string, matched bool, more ...slog.Attr) []slog.Attr {
	attrs := []slog.Attr{slog.String("method", req.Method)}

	if matched {
		attrs = append(attrs, slog.String("route", route))
	}

	return append(attrs, more...)
}

// disconnected reports whether err, returned for a request whose context is ctx, is down to the client's disconnect:
// net/http cancelled ctx, and err is that cancellation, or came after the response was committed, when it's most likely
// a failed write, which has no error of its own to match. An error matching os.ErrDeadlineExceeded never is: it's the
// server's own read or write timeout, which cancels ctx too, though the client may still be there.
func disconnected(ctx context.Context, err error, committed bool) bool {
	if !errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, os.ErrDeadlineExceeded) {
		return false
	}

	return committed || errors.Is(err, context.Canceled)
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
