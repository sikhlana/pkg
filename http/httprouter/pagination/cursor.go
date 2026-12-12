package pagination

import (
	"context"

	"github.com/labstack/echo/v5"

	"go.saifmahmud.name/pkg/http/httppagination"
)

// Cursor answers a keyset request: it resolves q's cursor page with p's keyring and sizes, runs fetch for that page,
// builds the neighbouring cursors from the rows with key, and responds with status 200, the page's rows in forward
// sort order as the body and the page's headers. fetch must bind page.FetchSize() as its limit, since the extra row
// tells whether another page follows, and return a backward page's rows in reverse sort order, as its reversed query
// reads them. Every error, from resolving, fetch, building the cursors or responding, is returned unchanged; one
// before responding writes no headers. It panics on a nil keyring or unusable sizes in p, as Pages says.
func Cursor[Row, K any](
	c *echo.Context,
	p Pages,
	q httppagination.CursorQuery,
	fetch func(context.Context, httppagination.CursorPage[K]) ([]Row, error),
	key func(Row) K,
	opts ...Option[Row],
) error {
	if p.Keyring == nil {
		panic("pagination: Cursor: nil keyring")
	}

	p.check("Cursor")

	page, err := q.Resolve[K](c.Request(), p.Keyring, p.DefaultSize, p.MaxSize)
	if err != nil {
		return err
	}

	ctx := c.Request().Context()

	rows, err := fetch(ctx, page)
	if err != nil {
		return err
	}

	pg, err := httppagination.NewCursorPaginator(ctx, rows, page, key)
	if err != nil {
		return err
	}

	return respond(c, pg, opts)
}
