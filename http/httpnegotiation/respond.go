package httpnegotiation

import (
	"context"
	"net/http"
)

// Exchange is a request and the response answering it. *echo.Context satisfies it, and a net/http handler can
// adapt its arguments.
type Exchange interface {
	Request() *http.Request
	Response() http.ResponseWriter
}

// Respond encodes v in the codec best matching the request's Accept header, among the codecs able to encode v, and
// writes it with code and the codec's media type as the Content-Type. A request without an Accept header, or one
// matching every type equally, is answered in JSON. It negotiates through the Negotiator on the request's context,
// or the built-in codecs alone when there's none.
//
// It fails with ErrNotAcceptable when the Accept header matches no codec able to encode v, and with the encoder's
// error when encoding fails, writing nothing in either case: v is encoded in full before anything is written.
func Respond(x Exchange, code int, v any) error {
	n, ok := FromContext(x.Request().Context())

	if !ok {
		n = &Negotiator{}
	}

	return n.respond(x, code, v)
}

// negotiatorKey is the context key a Negotiator travels under.
type negotiatorKey struct{}

// NewContext returns a copy of ctx carrying n, for Respond to negotiate through.
func NewContext(ctx context.Context, n *Negotiator) context.Context {
	return context.WithValue(ctx, negotiatorKey{}, n)
}

// FromContext returns the Negotiator ctx carries, reporting false when it carries none.
func FromContext(ctx context.Context) (*Negotiator, bool) {
	n, ok := ctx.Value(negotiatorKey{}).(*Negotiator)

	return n, ok && n != nil
}
