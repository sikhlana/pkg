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
// writes it with code and the codec's written media type as the Content-Type. A request without an Accept header, or
// one leaving several media types equally acceptable, is answered by the first codec, in chain order, able to encode
// v. It negotiates through the Negotiator on the request's context.
//
// It fails with ErrNoCodec when there's no Negotiator on the context or it has no codec that writes, with an *Error
// matching ErrNotAcceptable when the Accept header matches no codec able to encode v, and with the encoder's error
// when encoding fails, writing nothing in each case: v is encoded in full before anything is written.
func Respond(x Exchange, code int, v any) error {
	n, ok := FromContext(x.Request().Context())

	if !ok {
		return ErrNoCodec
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
