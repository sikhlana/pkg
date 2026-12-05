package pagination

import (
	"context"

	"github.com/labstack/echo/v5"

	"go.saifmahmud.name/pkg/http/httppagination"
)

// Simple answers an offset request without a total: it resolves q's page with p's sizes, runs list for that page,
// and responds with status 200, at most a page of rows as the body and the page's headers, reporting a next page
// exactly when list returned more rows than the page holds. list must bind page.FetchSize() as its limit, not
// page.Limit(): the extra row is how Simple knows another page follows, and without it no next page is ever reported.
// Every error, from resolving, list or responding, is returned unchanged; one before responding writes no headers. It
// panics on unusable sizes in p, as Pages says.
func Simple[Row any](
	c *echo.Context,
	p Pages,
	q httppagination.OffsetQuery,
	list func(context.Context, httppagination.Page) ([]Row, error),
	opts ...Option[Row],
) error {
	p.check("Simple")

	page, err := q.Resolve(p.DefaultSize, p.MaxSize)
	if err != nil {
		return err
	}

	rows, err := list(c.Request().Context(), page)
	if err != nil {
		return err
	}

	return respond(c, httppagination.NewSimplePaginator(rows, page), opts)
}
