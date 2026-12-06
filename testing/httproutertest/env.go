package httproutertest

import (
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httpserver/clientip"
)

// Env serves one server's production handler in-process. Build it with New or NewHandler. One Env serves every
// subtest of the test that built it; each request belongs to the test passed to Do.
type Env struct {
	name     string
	handler  http.Handler
	resolver clientip.Resolver
	codecs   []httpnegotiation.Codec
	tls      bool
}

// describe returns rec's status and body, for a failure message.
func describe(rec *httptest.ResponseRecorder) string {
	return fmt.Sprintf("status %d, body %q", rec.Code, rec.Body.String())
}

// claims reports whether c claims the bare media type mt, exactly or through its type's range.
func claims(c httpnegotiation.Codec, mt string) bool {
	t, _, _ := strings.Cut(mt, "/")

	for _, claim := range c.MediaTypes() {
		claim = strings.ToLower(claim)

		if claim == mt || claim == t+"/*" {
			return true
		}
	}

	return false
}

// bareMediaType returns contentType's media type without parameters, lowercased, reporting false when it's malformed.
func bareMediaType(contentType string) (string, bool) {
	mt, _, err := mime.ParseMediaType(contentType)

	return mt, err == nil
}
