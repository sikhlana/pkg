package httpauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/labstack/echo/v5"
)

// schemeBearer is the Authorization scheme a guard reads, matched ignoring case.
const schemeBearer = "Bearer"

// Authenticator checks bearer tokens of one kind, such as access keys or one issuer's JWTs, and returns the consumer's
// value of type T for each token it accepts. [KeyFormat.Keys] and the jwt subpackage's verifiers are authenticators; a
// consumer's own, such as token introspection, implements the same interface.
type Authenticator[T any] interface {
	// Matches reports whether token has the shape this authenticator takes, so a guard hands it the token. It's
	// cheap and does no I/O.
	Matches(token string) bool

	// Authenticate checks a token Matches accepted and returns its value. It refuses the token with an error matching
	// [ErrInvalidToken]; any other error means the token couldn't be checked, and fails the request unchanged.
	Authenticate(ctx context.Context, token string) (T, error)

	// SecurityScheme returns the name the authenticator's OpenAPI Security Scheme Object is listed under, and the
	// object as JSON.
	SecurityScheme() (name string, scheme json.RawMessage)
}

// Guard authenticates requests by their bearer token through its authenticators, as Echo middleware a handler
// attaches to its routes. It's safe for concurrent use.
type Guard[T any] struct {
	auths    []Authenticator[T]
	optional bool
}

// Required returns a guard that refuses a request without a bearer token. A token goes to the first of auths, in the
// order given, whose Matches accepts it.
func Required[T any](auths ...Authenticator[T]) *Guard[T] {
	return &Guard[T]{auths: slices.Clone(auths)}
}

// Optional returns a guard that lets a request without a bearer token through with no value on its context, and
// otherwise acts as [Required]'s does.
func Optional[T any](auths ...Authenticator[T]) *Guard[T] {
	return &Guard[T]{auths: slices.Clone(auths), optional: true}
}

// Middleware returns Echo middleware that reads the request's Authorization header, its Bearer scheme matched
// ignoring case, and hands the token to the first authenticator that matches it, putting the value it returns on the
// request's context for [FromContext]. A header with another scheme counts as no token, which a required guard
// refuses with an [*UnauthenticatedError] matching [ErrMissingToken] and an optional one lets through without a
// value. An empty token, a token no authenticator matches and one its authenticator refuses get an
// [*UnauthenticatedError] matching [ErrInvalidToken], which renders identically whatever the reason and names it only
// in its message. Any other error the authenticator returns fails the request unchanged, so it renders with its own
// status, or 500 without one: a request that couldn't be checked is never let through, nor told its token is bad.
func (g *Guard[T]) Middleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			r := c.Request()

			token, ok := bearer(r.Header.Get(echo.HeaderAuthorization))

			switch {
			case !ok && g.optional:
				return next(c)
			case !ok:
				return &UnauthenticatedError{}
			}

			v, err := g.authenticate(r.Context(), token)
			if err != nil {
				return err
			}

			c.SetRequest(r.WithContext(NewContext(r.Context(), v)))

			return next(c)
		}
	}
}

// SecuritySchemes returns each authenticator's OpenAPI Security Scheme Object by the name it's listed under. A name
// two authenticators share keeps the last one's.
func (g *Guard[T]) SecuritySchemes() map[string]json.RawMessage {
	schemes := make(map[string]json.RawMessage, len(g.auths))

	for _, a := range g.auths {
		name, scheme := a.SecurityScheme()
		schemes[name] = scheme
	}

	return schemes
}

// Optional reports whether the guard lets a request without a bearer token through.
func (g *Guard[T]) Optional() bool {
	return g.optional
}

// authenticate returns the value the first authenticator matching token returns for it, failing with an
// *UnauthenticatedError for a token no authenticator takes.
func (g *Guard[T]) authenticate(ctx context.Context, token string) (T, error) {
	var zero T

	if token == "" {
		return zero, &UnauthenticatedError{cause: fmt.Errorf("%w: empty", ErrInvalidToken)}
	}

	for _, a := range g.auths {
		if !a.Matches(token) {
			continue
		}

		v, err := a.Authenticate(ctx, token)

		switch {
		case errors.Is(err, ErrInvalidToken):
			return zero, &UnauthenticatedError{cause: err}
		case err != nil:
			return zero, err
		}

		return v, nil
	}

	return zero, &UnauthenticatedError{cause: fmt.Errorf("%w: no authenticator takes it", ErrInvalidToken)}
}

// bearer returns the token of an Authorization header value, reporting whether it holds the Bearer scheme. A bare
// Bearer, which net/textproto leaves when it trims a trailing space, holds an empty token.
func bearer(header string) (string, bool) {
	scheme, token, _ := strings.Cut(header, " ")

	if !strings.EqualFold(scheme, schemeBearer) {
		return "", false
	}

	return strings.TrimSpace(token), true
}
