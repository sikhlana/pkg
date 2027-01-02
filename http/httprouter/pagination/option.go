package pagination

import (
	"net/http"
	"net/url"

	"github.com/labstack/echo/v5"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
)

// Option sets the response body a [Pages] method builds from the page's rows. Without one, the body is the rows as they
// are; given several, the last applies.
type Option[Row any] struct {
	body func(items []Row) any
}

// Body returns an Option whose body is what fn builds from the page's rows, such as a proto list message, whose top
// level must be a message.
func Body[Row, B any](fn func([]Row) B) Option[Row] {
	return Option[Row]{body: func(items []Row) any {
		return fn(items)
	}}
}

// Map returns an Option whose body is the page's rows, each mapped by fn, in the page's order: a []Resp, which
// encodes as an empty list for an empty page.
func Map[Row, Resp any](fn func(Row) Resp) Option[Row] {
	return Option[Row]{body: func(items []Row) any {
		mapped := make([]Resp, len(items))

		for i, item := range items {
			mapped[i] = fn(item)
		}

		return mapped
	}}
}

// paginator is the part of every httppagination paginator a [Pages] method responds with.
type paginator[Row any] interface {
	Items() []Row
	WriteHeaders(h http.Header, u *url.URL)
}

// body returns the response body opts build from items: the last option's, or items without one.
func body[Row any](items []Row, opts []Option[Row]) any {
	if len(opts) == 0 {
		return items
	}

	return opts[len(opts)-1].body(items)
}

// respond writes p's headers and responds with status 200 and the body opts build from p's items.
func respond[Row any](c *echo.Context, p paginator[Row], opts []Option[Row]) error {
	b := body(p.Items(), opts)

	p.WriteHeaders(c.Response().Header(), c.Request().URL)

	return httpnegotiation.Respond(c, http.StatusOK, b)
}
