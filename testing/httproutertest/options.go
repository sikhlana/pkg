package httproutertest

import "net/http"

// RequestOption adjusts a request Do sends. Options run after Do has built the request, so a header an option sets
// wins over Do's own. A body Do encodes through the app's codecs is set after them, so an option can't change it,
// though the Content-Type WithContentType sets picks its codec.
type RequestOption func(*http.Request)

// WithHeader sets the header key to value, replacing any value it had. Host sets the request's host, where net/http
// keeps it and a router reads it, rather than a header.
func WithHeader(key, value string) RequestOption {
	return func(r *http.Request) {
		if http.CanonicalHeaderKey(key) == "Host" {
			r.Host = value

			return
		}

		r.Header.Set(key, value)
	}
}

// WithCookie adds c to the request's Cookie header.
func WithCookie(c *http.Cookie) RequestOption {
	return func(r *http.Request) {
		r.AddCookie(c)
	}
}

// WithAccept sets the Accept header. Without it the request has none, so the server answers with its own default.
func WithAccept(accept string) RequestOption {
	return WithHeader("Accept", accept)
}

// WithContentType sets the Content-Type header. A string, []byte or io.Reader body is sent under it unchanged; any
// other body is encoded by the first codec claiming it that can encode the body.
func WithContentType(contentType string) RequestOption {
	return WithHeader("Content-Type", contentType)
}

// WithRemoteAddr sets the request's remote address, host:port, which the server's trusted proxies are checked
// against when it resolves the client IP. Without it the address is httptest's 192.0.2.1:1234.
func WithRemoteAddr(addr string) RequestOption {
	return func(r *http.Request) {
		r.RemoteAddr = addr
	}
}
