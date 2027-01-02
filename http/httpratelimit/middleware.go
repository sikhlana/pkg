package httpratelimit

import (
	"net/http"
	"strconv"

	"github.com/labstack/echo/v5"
)

// The headers a limiter's middleware sets, X-RateLimit-Limit and X-RateLimit-Remaining in their canonical form, as
// net/http sends them.
const (
	headerLimit     = "X-Ratelimit-Limit"
	headerRemaining = "X-Ratelimit-Remaining"
)

// Middleware returns Echo middleware that takes a token from the bucket of the key key returns for each request. An
// allowed request goes to the next handler with X-RateLimit-Limit, the burst, and X-RateLimit-Remaining, the whole
// tokens left. A refused one gets both, with X-RateLimit-Remaining 0, and the middleware returns a [*LimitedError]
// for the router's error handler to render, its Retry-After coming from the error's [LimitedError.Header], not from
// the middleware. A request whose key is empty, or that the cache failed to decide, goes to the next handler with no
// headers set, leaving any an outer limiter set. A request whose context ended returns the context's error. Stacked
// on one route, each limiter that decides from a bucket sets the headers as it runs, so the last of those before the
// handler sets the ones sent, and a refusal sends the refusing limiter's.
func (l *Limiter) Middleware(key KeyFunc) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			r := c.Request()
			ctx := r.Context()

			d, err := l.Allow(ctx, key(ctx, r))

			switch {
			case err != nil && ctx.Err() != nil:
				return err
			case err != nil, d.Limit == 0:
				return next(c)
			}

			d.setHeaders(c.Response().Header())

			if !d.Allowed {
				return &LimitedError{RetryAfter: d.RetryAfter}
			}

			return next(c)
		}
	}
}

// setHeaders sets on h the X-RateLimit headers of d, a decision a bucket made.
func (d Decision) setHeaders(h http.Header) {
	h.Set(headerLimit, strconv.Itoa(d.Limit))
	h.Set(headerRemaining, strconv.Itoa(d.Remaining))
}
