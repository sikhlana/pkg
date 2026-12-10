// Package httpclienttest fakes the outgoing side of an app's HTTP clients for tests. A test registers answers under
// [net/http.ServeMux] patterns, and every request a client sends is matched against them, recorded, and answered through
// the app's own codecs, so client code is tested without the network but with the client, middleware and encoding
// production runs. A request nobody stubbed fails the test, even when the code under test swallows its error.
//
// Under fx, [Fake.Option] decorates [httpclient.Provider] so every client it builds sends through the fake, beneath its
// own middleware. Without fx, [Fake.Transport] wraps a round tripper for a client built by hand.
package httpclienttest

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
)

// Option sets up a [Fake] that [New] returns.
type Option func(*options)

// options holds what a Fake's Options set.
type options struct {
	codecs []httpnegotiation.Codec
}

// WithCodecs gives the fake the codecs [Value] answers are encoded with and [Record.Decode] decodes through, for a fake
// used without fx. Under fx, [Fake.Option] replaces them with the app's codec group. A fake given none fails the test on
// a Value answer or a Record.Decode.
func WithCodecs(codecs ...httpnegotiation.Codec) Option {
	return func(o *options) {
		o.codecs = append(o.codecs, codecs...)
	}
}

// New returns a [Fake] belonging to t: its failures, a stray request among them, fail t. Codecs that
// [httpnegotiation.NewNegotiator] rejects fail t at once.
func New(t testing.TB, opts ...Option) *Fake {
	t.Helper()

	var o options

	for _, opt := range opts {
		opt(&o)
	}

	n, err := httpnegotiation.NewNegotiator(o.codecs...)
	require.NoError(t, err, "httpclienttest: building negotiator")

	return &Fake{
		t:          t,
		answers:    http.NewServeMux(),
		allowed:    http.NewServeMux(),
		negotiator: n,
	}
}
