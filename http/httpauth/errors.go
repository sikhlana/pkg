package httpauth

import (
	"errors"
	"net/http"
)

var (
	// ErrMissingToken matches the [*UnauthenticatedError] a required guard returns for a request without a bearer
	// token.
	ErrMissingToken = errors.New("missing bearer token")

	// ErrInvalidToken matches the [*UnauthenticatedError] a guard returns for a bearer token it can't accept. An
	// [Authenticator], a key lookup or a claims resolver refuses a token by returning an error that matches it; every
	// other error they return fails the request unchanged.
	ErrInvalidToken = errors.New("invalid bearer token")

	// ErrInvalidPrefix is returned by [NewKeyFormat] for a prefix that isn't a lowercase letter followed by lowercase
	// letters, digits and single underscores, ending in a letter or a digit, at most 32 characters. The error carries
	// the prefix.
	ErrInvalidPrefix = errors.New("invalid key prefix")
)

// headerWWWAuthenticate is the header [UnauthenticatedError.Header] carries, WWW-Authenticate in its canonical form,
// so the header's methods find it.
const headerWWWAuthenticate = "Www-Authenticate"

// UnauthenticatedError is the error a guard returns when it refuses a request: a required guard's request without a
// bearer token, matching [ErrMissingToken], or any guard's request with a token it can't accept, matching
// [ErrInvalidToken]. It renders through httpproblem as a 401 titled Unauthorized, with no detail, so the problem never
// says which check failed, and with the RFC 6750 WWW-Authenticate header from [UnauthenticatedError.Header]. The zero
// value is the refusal of a request without a token.
type UnauthenticatedError struct {
	invalid bool
}

// Error returns the message of the sentinel the error matches.
func (e *UnauthenticatedError) Error() string {
	return e.Unwrap().Error()
}

// Unwrap returns [ErrInvalidToken] for a refused token and [ErrMissingToken] for a missing one.
func (e *UnauthenticatedError) Unwrap() error {
	if e.invalid {
		return ErrInvalidToken
	}

	return ErrMissingToken
}

// StatusCode returns 401.
func (*UnauthenticatedError) StatusCode() int {
	return http.StatusUnauthorized
}

// Title returns "Unauthorized".
func (*UnauthenticatedError) Title() string {
	return http.StatusText(http.StatusUnauthorized)
}

// Header returns the WWW-Authenticate header RFC 6750 gives a refusal: Bearer, with error="invalid_token" when a token
// was sent.
func (e *UnauthenticatedError) Header() http.Header {
	challenge := "Bearer"

	if e.invalid {
		challenge += ` error="invalid_token"`
	}

	return http.Header{headerWWWAuthenticate: {challenge}}
}
