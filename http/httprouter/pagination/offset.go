package pagination

import (
	"context"

	"github.com/labstack/echo/v5"

	"go.saifmahmud.name/pkg/http/httppagination"
)

// Offset answers an offset request with a total: it resolves q's page with p's sizes, runs count, then list for that
// page, and responds with status 200, the page's body and its headers. A page starting at or past the count skips
// list and answers with an empty page. list binds page.Limit() and page.Offset(). Every error, from resolving, count,
// list or responding, is returned unchanged; one before responding writes no headers. It panics on unusable sizes in
// p, as Pages says.
func Offset[Row any](
	c *echo.Context,
	p Pages,
	q httppagination.OffsetQuery,
	count func(context.Context) (int, error),
	list func(context.Context, httppagination.Page) ([]Row, error),
	opts ...Option[Row],
) error {
	p.check("Offset")

	page, err := q.Resolve(p.DefaultSize, p.MaxSize)
	if err != nil {
		return err
	}

	ctx := c.Request().Context()

	total, err := count(ctx)
	if err != nil {
		return err
	}

	var rows []Row

	if page.Offset() < total {
		rows, err = list(ctx, page)
		if err != nil {
			return err
		}
	}

	return respond(c, httppagination.NewPaginator(rows, total, page), opts)
}
