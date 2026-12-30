package httprouter

import (
	"net/http"
	"reflect"

	"github.com/labstack/echo/v5"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
)

// binder binds a body the negotiator claims through it, after path values and, for GET, DELETE, HEAD and QUERY,
// query values, as Echo's DefaultBinder orders them. A claimed body every claiming codec declines fails as
// unsupported. Every other request goes to the DefaultBinder whole, so urlencoded, multipart, application/xml and any
// body no codec claims bind exactly as Echo binds them.
type binder struct {
	negotiator *httpnegotiation.Negotiator
}

// Bind binds c's request into target.
func (b binder) Bind(c *echo.Context, target any) error {
	if !b.negotiator.Claims(c.Request()) {
		return (&echo.DefaultBinder{}).Bind(c, target)
	}

	if takesValues(target) {
		if err := bindValues(c, target); err != nil {
			return err
		}
	}

	_, err := b.negotiator.Bind(c.Request(), target)

	return err
}

// bindValues binds c's path values into target and, for GET, DELETE, HEAD and QUERY, its query values after them.
func bindValues(c *echo.Context, target any) error {
	if err := echo.BindPathValues(c, target); err != nil {
		return err
	}

	switch c.Request().Method {
	case http.MethodGet, http.MethodDelete, http.MethodHead, echo.QUERY:
		return echo.BindQueryParams(c, target)
	default:
		return nil
	}
}

// takesValues reports whether path and query values can go into target. Echo refuses them with a 400 for a map whose
// elements hold neither a string nor a list of strings, such as a map[string]bool, and its DefaultBinder then ignores
// that when the body is one it decodes, as a claimed body is. Its error for that is unexported, so the map's type is
// checked here, by the rule Echo's bindData checks it with.
func takesValues(target any) bool {
	t := reflect.TypeOf(target)

	if t == nil || t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Map ||
		t.Elem().Key().Kind() != reflect.String {
		return true
	}

	element := t.Elem().Elem()

	return reflect.TypeFor[string]().AssignableTo(element) || reflect.TypeFor[[]string]().AssignableTo(element)
}

// carry puts n on each request's context, for httpnegotiation.Respond.
func carry(n *httpnegotiation.Negotiator) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			r := c.Request()
			c.SetRequest(r.WithContext(httpnegotiation.NewContext(r.Context(), n)))

			return next(c)
		}
	}
}
