package httpratelimit

import (
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v5"
)

// The headers a limiter's middleware sets, X-RateLimit-Limit and X-RateLimit-Remaining in their canonical form, as
// net/http sends them.
const (
	headerLimit      = "X-Ratelimit-Limit"
	headerRemaining  = "X-Ratelimit-Remaining"
	headerRetryAfter = "Retry-After"
)

// Middleware returns Echo middleware that takes a token from the bucket of the key key returns for each request. An
// allowed request goes to the next handler with X-RateLimit-Limit, the burst, and X-RateLimit-Remaining, the whole
// tokens left. A refused one gets both, with X-RateLimit-Remaining 0, and Retry-After in whole seconds, rounded up,
// and the middleware returns a [*LimitedError] for the router's error handler to render. A request whose key is empty,
// or that the cache failed to decide, goes to the next handler with no headers set, leaving any an outer limiter set. A
// request whose context ended returns the context's error. Stacked on one route, each limiter that decides from a
// bucket sets the headers as it runs, so the last of those before the handler sets the ones sent, and a refusal sends
// the refusing limiter's.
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

			setHeaders(c.Response().Header(), d)

			if !d.Allowed {
				return &LimitedError{RetryAfter: d.RetryAfter}
			}

			return next(c)
		}
	}
}

// setHeaders sets the rate-limit headers of a decision a bucket made.
func setHeaders(h http.Header, d Decision) {
	h.Set(headerLimit, strconv.Itoa(d.Limit))
	h.Set(headerRemaining, strconv.Itoa(d.Remaining))

	if !d.Allowed {
		h.Set(headerRetryAfter, strconv.FormatInt(int64((d.RetryAfter+time.Second-1)/time.Second), 10))
	}
}
