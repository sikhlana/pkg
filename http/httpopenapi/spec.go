package httpopenapi

import (
	"strings"

	"github.com/labstack/echo/v5"
)

const (
	// DefaultPath is the path the document is served at when Spec.Path is empty.
	DefaultPath = "/openapi.json"

	// DefaultVersion is the document's info version when Spec.Version is empty.
	DefaultVersion = "0.0.0"
)

// Spec is one documented server's settings: the operator's Config beside the developer's choices. ProvideServer's
// docConfig constructor returns it, and New takes it in Params.
type Spec struct {
	// Config is the operator's part, loaded from config.
	Config Config

	// Path is where the document is served, for GET and HEAD, without a trailing slash, which the router removes
	// before routing. Empty means DefaultPath.
	Path string

	// Middleware runs on the document's routes only, as route middleware, such as a check that gates the document.
	Middleware []echo.MiddlewareFunc

	// Title is the document's info title. Empty means the server's name under ProvideServer; New leaves it empty,
	// which OpenAPI doesn't allow, so a router built by hand sets it.
	Title string

	// Version is the document's info version, the API's own version. Empty means DefaultVersion.
	Version string

	// Description is the document's info description, in CommonMark. Empty leaves it out.
	Description string
}

// path returns the path the document is served at, without a trailing slash, which the router removes from every
// request before routing.
func (s Spec) path() string {
	if s.Path == "" {
		return DefaultPath
	}

	if p := strings.TrimRight(s.Path, "/"); p != "" {
		return p
	}

	return "/"
}

// version returns the document's info version.
func (s Spec) version() string {
	if s.Version == "" {
		return DefaultVersion
	}

	return s.Version
}
