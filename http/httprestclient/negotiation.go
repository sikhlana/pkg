package httprestclient

import (
	"strings"

	"resty.dev/v3"

	"github.com/sikhlana/pkg/http/httpnegotiation"
)

// negotiate returns a request middleware setting a request's Accept and Content-Type from codecs, sorted by the media
// type each writes, as NewProvider describes. It runs before resty merges the client's headers into the request's,
// so it checks both.
func negotiate(codecs []httpnegotiation.Codec) resty.RequestMiddleware {
	return func(c *resty.Client, r *resty.Request) error {
		if a, ok := accept(codecs, r.Result); ok && !headerSet(c, r, "Accept") {
			r.Header.Set("Accept", a)
		}

		if r.Body != nil && !headerSet(c, r, "Content-Type") {
			for _, codec := range codecs {
				if codec.Supports(r.Body) {
					r.Header.Set("Content-Type", codec.MediaTypes()[0])

					break
				}
			}
		}

		return nil
	}
}

// headerSet reports whether r or c sets the header key.
func headerSet(c *resty.Client, r *resty.Request, key string) bool {
	return r.Header.Get(key) != "" || c.Header().Get(key) != ""
}

// accept returns the Accept header for a request with result, reporting false when no codec supports it: resty sends
// no Accept by default, and a request no codec changes is sent as it would be without them.
func accept(codecs []httpnegotiation.Codec, result any) (string, bool) {
	if result == nil {
		return "", false
	}

	var b strings.Builder

	for _, codec := range codecs {
		if codec.Supports(result) {
			b.WriteString(codec.MediaTypes()[0])
			b.WriteString(", ")
		}
	}

	if b.Len() == 0 {
		return "", false
	}

	b.WriteString("application/json;q=0.9")

	return b.String(), true
}
