package httproutertest

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httpserver/clientip"
)

// Do sends a request for method and target to the server and returns its response. The request carries t's context
// values but not its cancellation, so a request from t.Cleanup still arrives live, and the server's client IP resolver,
// as the server's requests do. It arrives over TLS, with a completed connection state whose server name is the
// request's host without its port, empty for an IP address, only when the server's Config enables TLS, whatever the
// target's scheme.
//
// A nil body sends none, with no Content-Type. A string, []byte or io.Reader body is sent unchanged, under the
// Content-Type WithContentType sets, if any; a *bytes.Buffer's, *bytes.Reader's or *strings.Reader's length is sent,
// and any other io.Reader's is left unknown. Any other body is encoded through
// the app's codecs: by the first, in chain order, that can encode it, under its Content-Type, or, with
// WithContentType, by the first claiming that media type that can encode it. A body no codec can encode fails t,
// naming its type. An encoded body is set after the options run, so no option can change it; WithContentType still
// picks the codec. Accept stays unset unless WithAccept sets it, so the server answers with its own default.
//
// A handler's http.ResponseController can flush, set deadlines and enable full duplex, as on a running server, though a
// deadline never passes. It can't hijack the connection, since there's none.
func (e *Env) Do(t testing.TB, method, target string, body any, opts ...RequestOption) *httptest.ResponseRecorder {
	t.Helper()

	var r io.Reader = http.NoBody

	switch b := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(b)
	case []byte:
		r = bytes.NewReader(b)
	case io.Reader:
		r = b
	}

	// Without t's cancellation, which ends before t's cleanups run, so a cleanup can still tear down through the API;
	// the router's own timeout bounds the request.
	ctx := clientip.NewContext(context.WithoutCancel(t.Context()), e.resolver)

	req := httptest.NewRequestWithContext(ctx, method, target, r)

	for _, opt := range opts {
		opt(req)
	}

	// httptest sets TLS for an https:// target; only the server's Config decides it here. Set after the options, the
	// server name follows the final host.
	req.TLS = nil

	if e.tls {
		req.TLS = &tls.ConnectionState{
			Version:           tls.VersionTLS13,
			HandshakeComplete: true,
			ServerName:        serverName(req.Host),
		}
	}

	switch body.(type) {
	case nil, string, []byte, io.Reader:
	default:
		e.encode(t, req, body)
	}

	rec := httptest.NewRecorder()

	e.handler.ServeHTTP(responseWriter{rec}, req)

	return rec
}

// responseWriter is a recorder that also takes the calls an http.ResponseController makes on a server's connection to
// extend its deadlines and to answer while reading the body. With no connection they have nothing to change, so each
// succeeds, as it does on a running server. Hijack stays unsupported.
type responseWriter struct {
	*httptest.ResponseRecorder
}

func (responseWriter) SetReadDeadline(time.Time) error {
	return nil
}

func (responseWriter) SetWriteDeadline(time.Time) error {
	return nil
}

func (responseWriter) EnableFullDuplex() error {
	return nil
}

// serverName returns the server name a TLS handshake for host would carry: the host without its port, or nothing for
// an IP address, which SNI never names.
func serverName(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}

	if net.ParseIP(strings.Trim(host, "[]")) != nil {
		return ""
	}

	return host
}

// encode encodes body into req through the codec its Content-Type, or its absence, picks, and sets the Content-Type
// when the test didn't.
func (e *Env) encode(t testing.TB, req *http.Request, body any) {
	t.Helper()

	contentType := req.Header.Get("Content-Type")

	codec := e.encoder(t, contentType, body)
	require.NotNilf(
		t,
		codec,
		"httproutertest: server %q: no codec can encode a %T body as %q",
		e.name,
		body,
		contentType,
	)

	var buf bytes.Buffer

	require.NoErrorf(t, codec.Encode(&buf, body), "httproutertest: server %q: encoding a %T body", e.name, body)

	if contentType == "" {
		req.Header.Set("Content-Type", codec.ContentType())
	}

	req.Body = io.NopCloser(&buf)
	req.ContentLength = int64(buf.Len())
}

// encoder returns the first codec, in chain order, that writes, can encode v and, when contentType is set, claims its
// media type, or nil when there's none.
func (e *Env) encoder(t testing.TB, contentType string, v any) httpnegotiation.Codec {
	t.Helper()

	var mt string

	if contentType != "" {
		var ok bool

		mt, ok = bareMediaType(contentType)
		require.Truef(t, ok, "httproutertest: server %q: malformed content type %q", e.name, contentType)
	}

	for _, c := range e.codecs {
		if c.ContentType() == "" || !c.CanEncode(v) || mt != "" && !claims(c, mt) {
			continue
		}

		return c
	}

	return nil
}
