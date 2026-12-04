package httprouter

import (
	"net/http"

	"github.com/labstack/echo/v5"

	"github.com/sikhlana/pkg/http/httpnegotiation"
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

	if err := echo.BindPathValues(c, target); err != nil {
		return err
	}

	switch c.Request().Method {
	case http.MethodGet, http.MethodDelete, http.MethodHead, echo.QUERY:
		if err := echo.BindQueryParams(c, target); err != nil {
			return err
		}
	}

	_, err := b.negotiator.Bind(c.Request(), target)

	return err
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
