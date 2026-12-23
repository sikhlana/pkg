package precognition

import (
	"context"
	"net/http"
)

// headerPrecognition is the header a request sends to ask for precognition, and a precognitive answer carries.
const headerPrecognition = "Precognition"

// contextKey is the context key the precognitive marker travels under.
type contextKey struct{}

// Requested reports whether r asks for precognition, its Precognition header being exactly true. Middleware before the
// route's, such as a rate limiter's key function, runs before [For] marks anything, so it reads the header through
// Requested to treat precognitive requests apart.
func Requested(r *http.Request) bool {
	return r.Header.Get(headerPrecognition) == "true"
}

// IsPrecognitive reports whether ctx belongs to a precognitive validation: the context [For] hands
// [echo.Context.ValidateCtx], and so every rule it runs, for a precognitive request. A rule with a costly lookup can
// skip it while the user is filling in a form. The handler's own validation never reports true, since the handler
// doesn't run for a precognitive request.
func IsPrecognitive(ctx context.Context) bool {
	precognitive, _ := ctx.Value(contextKey{}).(bool)

	return precognitive
}

// withPrecognitive returns ctx marked as belonging to a precognitive validation.
func withPrecognitive(ctx context.Context) context.Context {
	return context.WithValue(ctx, contextKey{}, true)
}
