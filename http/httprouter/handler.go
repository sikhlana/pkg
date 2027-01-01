package httprouter

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"
)

// Mount returns a Handler serving h for every method under prefix, with the prefix stripped from the path h sees:
// mounted under "/health", h serves GET /health/readyz as GET /readyz. Paths outside the prefix, and the bare prefix
// itself, get the router's own answers; h answers every other path under it, unknown ones included. The request's span
// is named for the route prefix + "/*". The prefix must be non-empty, start with "/" and not end with "/", so a mount
// never takes over the router's unknown paths; any other fails the router's build with an error matching
// ErrInvalidPrefix and ErrRouteRegistration.
func Mount(prefix string, h http.Handler) Handler {
	return mount{prefix: prefix, handler: h}
}

// mount is the Handler Mount returns.
type mount struct {
	prefix  string
	handler http.Handler
}

// Register routes everything under the prefix to the handler, or panics with ErrInvalidPrefix, which the Provider
// recovers into ErrRouteRegistration.
func (m mount) Register(g *echo.Group) {
	if m.prefix == "" || !strings.HasPrefix(m.prefix, "/") || strings.HasSuffix(m.prefix, "/") {
		panic(fmt.Errorf("%w: %q", ErrInvalidPrefix, m.prefix))
	}

	g.Any(m.prefix+"/*", echo.WrapHandler(http.HandlerFunc(m.serve)))
}

// serve passes r to the handler with the prefix stripped, on a copy of r as [http.StripPrefix] makes, and puts the
// multipart form the handler parsed back on r: net/http removes a form's temp files only through the request it handed
// out, and returnForm passes the form on from there.
func (m mount) serve(w http.ResponseWriter, r *http.Request) {
	http.StripPrefix(m.prefix, http.HandlerFunc(func(w http.ResponseWriter, stripped *http.Request) {
		defer func() {
			if stripped.MultipartForm != nil {
				r.MultipartForm = stripped.MultipartForm
			}
		}()

		m.handler.ServeHTTP(w, stripped)
	})).ServeHTTP(w, r)
}

// RegisterFunc adapts a function to a Handler: Register calls it with the handler's group, so the routes and
// middleware it adds get the same scope as any handler's.
type RegisterFunc func(g *echo.Group)

// Register calls f.
func (f RegisterFunc) Register(g *echo.Group) {
	f(g)
}
