package jwt

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrInvalidName fails startup for an issuer [DeclareIssuer] is given, and is what [Verifiers.Verifier] returns for
	// a name asked for, that's empty or holds a character other than a lowercase letter, a digit, "-" or "_". The
	// error carries the name. It's fxwiring's, so it also matches another module's invalid name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrUndeclared fails startup for an entry in [Config.Issuers] naming no issuer [DeclareIssuer] declared, naming
	// its key and the declared issuers, and is what [Verifiers.Verifier] returns for a name no issuer was declared
	// under. It's fxwiring's, so it also matches another module's undeclared name.
	ErrUndeclared = fxwiring.ErrUndeclared

	// ErrUnconfiguredIssuer fails startup for an issuer [DeclareIssuer] declared that [Config.Issuers] has no entry
	// for, since its JWKS URL, iss and audiences have no defaults, and is what [Verifiers.Verifier] returns for one
	// built by hand. The error carries the name.
	ErrUnconfiguredIssuer = errors.New("unconfigured jwt issuer")

	// ErrDuplicateIssuer fails startup for an issuer [DeclareIssuer] declared twice, whatever the settings, so an
	// issuer never has two leeways to pick from. The error carries the name.
	ErrDuplicateIssuer = errors.New("duplicate jwt issuer")

	// ErrStarted is returned by [Verifiers.Verifier] once the app has started: ask for verifiers in a handler's
	// constructor, while the graph is built.
	ErrStarted = errors.New("jwt verifiers already started")

	// ErrUnavailable matches the [*UnavailableError] a verifier returns when its issuer's keys can't be fetched, and
	// the error [Verifiers.Ready] returns while an issuer's keys have never been fetched.
	ErrUnavailable = errors.New("jwt issuer keys unavailable")
)

// UnavailableError is the error a verifier returns for a token it can't check because its issuer's keys can't be
// fetched: before they're first fetched, or after a refresh for an unknown key ID failed. It matches
// [ErrUnavailable] and renders through httpproblem as a 503 problem with a detail naming nothing internal and the
// Retry-After header from [UnavailableError.Header]. It's never a refusal: a client keeps its token.
type UnavailableError struct {
	// Issuer is the issuer's declared name. Only [UnavailableError.Error] names it, for logs.
	Issuer string

	// RetryAfter is how long until the issuer's keys are fetched again.
	RetryAfter time.Duration
}

// Error returns [ErrUnavailable]'s message followed by the issuer's name.
func (e *UnavailableError) Error() string {
	return ErrUnavailable.Error() + ": " + e.Issuer
}

// Unwrap returns [ErrUnavailable].
func (*UnavailableError) Unwrap() error {
	return ErrUnavailable
}

// StatusCode returns 503.
func (*UnavailableError) StatusCode() int {
	return http.StatusServiceUnavailable
}

// Detail says the token couldn't be checked and when to retry, naming nothing internal.
func (*UnavailableError) Detail() string {
	return "The credentials can't be checked right now. Retry after the time the Retry-After header gives."
}

// headerRetryAfter is the header [UnavailableError.Header] carries.
const headerRetryAfter = "Retry-After"

// Header returns the Retry-After header: [UnavailableError.RetryAfter] in whole seconds, rounded up, and at least 1.
func (e *UnavailableError) Header() http.Header {
	seconds := max(int64((e.RetryAfter+time.Second-1)/time.Second), 1)

	return http.Header{headerRetryAfter: {strconv.FormatInt(seconds, 10)}}
}

// fetchError is a failed fetch of one JWKS URL, so a failure httprc reports without saying which URL it fetched is
// recorded against the right one.
type fetchError struct {
	keys *keySource
	err  error
}

// Error returns the failure's message.
func (e *fetchError) Error() string {
	return e.err.Error()
}

// Unwrap returns the failure.
func (e *fetchError) Unwrap() error {
	return e.err
}
