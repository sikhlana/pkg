package httpratelimit

import (
	"errors"
	"net/http"
	"strconv"
	"time"
)

var (
	// ErrLimited matches the [*LimitedError] a limiter's middleware returns for a request over its limit.
	ErrLimited = errors.New("rate limit exceeded")

	// ErrLimitTooLong fails validation for a limit whose burst times every, the time a bucket takes to refill from
	// empty, is longer than a time.Duration holds, about 292 years.
	ErrLimitTooLong = errors.New("rate limit refill time too long")

	// ErrInvalidName is returned by [Limiters.Limiter] for a name that is empty or holds a character other than a
	// letter, a digit, "-", "_" or ".". The error carries the name.
	ErrInvalidName = errors.New("invalid limiter name")
)

// LimitedError is the error a limiter's middleware returns for a request over its limit. It matches [ErrLimited] and
// renders as a 429 problem, its status, title, detail and Retry-After header read by httpproblem through their
// methods, so it answers with Retry-After wherever a router renders it, the middleware or a handler having returned
// it. An error handler rendering errors without httpproblem's writer drops the header.
type LimitedError struct {
	// RetryAfter is how long until the request would be allowed.
	RetryAfter time.Duration
}

// Error returns [ErrLimited]'s message.
func (*LimitedError) Error() string {
	return ErrLimited.Error()
}

// Unwrap returns [ErrLimited].
func (*LimitedError) Unwrap() error {
	return ErrLimited
}

// StatusCode returns 429.
func (*LimitedError) StatusCode() int {
	return http.StatusTooManyRequests
}

// Title returns "Too Many Requests".
func (*LimitedError) Title() string {
	return http.StatusText(http.StatusTooManyRequests)
}

// Detail says the request was refused and when to retry, naming nothing internal.
func (*LimitedError) Detail() string {
	return "Too many requests. Retry after the time the Retry-After header gives."
}

// headerRetryAfter is the header [LimitedError.Header] carries.
const headerRetryAfter = "Retry-After"

// Header returns the Retry-After header: [LimitedError.RetryAfter] in whole seconds, rounded up, and at least 1, so a
// zero or negative RetryAfter doesn't tell a client to retry at once.
func (e *LimitedError) Header() http.Header {
	seconds := max(int64((e.RetryAfter+time.Second-1)/time.Second), 1)

	return http.Header{headerRetryAfter: {strconv.FormatInt(seconds, 10)}}
}
