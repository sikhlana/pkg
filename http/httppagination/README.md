# http/httppagination

Paginates list endpoints over SQL the handler writes and runs: offset pages with a total, simple offset pages that fetch one row more than a page instead of counting, and keyset cursor pages. Navigation and counts go in the Link and Pagination-* response headers, so the body is the bare list, and cursors are signed and bound to the listing they were issued for. It imports neither httprouter nor Echo, so a store package can use its types without building the HTTP stack.

## Configuration

The Config holds the cursor signing keys; only an app with cursor endpoints needs it. configloader validates it when it loads it.

| Field | Type | Description |
|-------|------|-------------|
| keys | []configvalue.Bytes | The cursor signing keys, at least one, each a literal or a file: URI by [config/configvalue](../../config/configvalue/README.md)'s rules, and each at least 32 bytes. A key is used byte for byte as given: a literal's text, or a file's whole contents, trailing newline included, with no base64 decoding. Configure every replica the same way, since a literal and a file holding the same text plus a newline are different keys. The first key signs; every key verifies. The list is read once, at startup; a key file's contents are re-read at most every 30 seconds, as it rotates. |

A Config without keys fails its validate tag under keys. A key under 32 bytes, as a literal or in its file, fails startup with ErrShortKey; a rotated file holding one is rejected and logged, and the keys in use stay in use.

```toml
[api.pagination]
keys = ["file:///run/secrets/pagination-key"]
```

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides the app's *Signer from its Config and *slog.Logger. List it once; the app supplies or provides the Config from its own config. |
| Config | The cursor signing settings, described under Configuration. |
| Signer | Signs cursors with the first key and verifies them with every key. Safe for concurrent use; one Signer serves every endpoint's key type. |
| New | Returns a Signer over Params.Config's keys. Fails with ErrNoKeys without keys, with ErrShortKey for a key under 32 bytes, and with configvalue's errors for a key file it can't read. |
| Params | New's input. |
| Params.Config | The signing keys. |
| Params.Logger | Receives the keys' load and reload records. |
| OffsetQuery | An offset request's page and per_page query parameters, to embed in a handler's request struct. Absent values stay nil; a sent value below 1, or a page above 4294967295, fails validation. |
| OffsetQuery.Page | The 1-based page number, nil when the request sent none. |
| OffsetQuery.PerPage | The page size, nil when the request sent none. |
| OffsetQuery.Resolve | Returns the Page to read, from the endpoint's default page size and cap: page 1 and the default when absent. A page size above the cap fails with an error matching ErrPerPageTooLarge. |
| Page | One offset page: its number and size. |
| Page.Number | The 1-based page number. |
| Page.Size | The most items the page holds. |
| Page.Offset | The rows before the page, to bind as OFFSET. A Number below 1 counts as 1 and one above 4294967295 as 4294967295; an offset past the largest int is the largest int. |
| Page.Limit | Size, to bind as LIMIT for a page with a total. |
| Page.FetchSize | Size plus one, to bind as LIMIT for a simple page. |
| Paginator | One offset page out of a known total. |
| NewPaginator | Returns the Paginator for a Page from its rows and the total count. |
| Paginator.Items | The page's items, an empty slice rather than nil. |
| Paginator.Map | Returns a Paginator with each item transformed and the same position. |
| Paginator.CurrentPage | The page's number. |
| Paginator.PerPage | The page size. |
| Paginator.Total | The matching rows across every page. |
| Paginator.LastPage | The last page's number, 1 when nothing matches. |
| Paginator.PrevPage | The page before and true, or false on the first page. A page past the last has the last page before it. |
| Paginator.NextPage | The page after and true, or false on the last page and past it. |
| Paginator.WriteHeaders | Sets the page's headers and Link from the request's URL, as the header table lists. |
| SimplePaginator | One offset page without a total. |
| NewSimplePaginator | Returns the SimplePaginator for a Page from up to Page.FetchSize rows: a next page exactly when the extra row is there, which it drops. |
| SimplePaginator.Items | The page's items, without the extra row, an empty slice rather than nil. |
| SimplePaginator.Map | Returns a SimplePaginator with each item transformed and the same position. |
| SimplePaginator.CurrentPage | The page's number. |
| SimplePaginator.PerPage | The page size. |
| SimplePaginator.PrevPage | The page before and true, or false on the first page. |
| SimplePaginator.NextPage | The page after and true when the extra row was there, or false. |
| SimplePaginator.WriteHeaders | Sets the page's headers and Link from the request's URL, as the header table lists. |
| CursorQuery | A cursor request's cursor and per_page query parameters, to embed in a handler's request struct. No cursor means the first page; per_page is validated as OffsetQuery's is. |
| CursorQuery.Cursor | The opaque cursor, empty for the first page. |
| CursorQuery.PerPage | The page size, nil when the request sent none. |
| CursorQuery.Resolve | Returns the CursorPage the request asks for, decoding its cursor into the endpoint's key type against the request's Scope. A page size above the cap fails with an error matching ErrPerPageTooLarge, and a bad cursor with one matching ErrInvalidCursor. |
| CursorPage | One cursor page: its size, and the key and direction it starts from. |
| CursorPage.Size | The most items the page holds. |
| CursorPage.Key | The sort-key values the page starts after and true, or false on the first page. |
| CursorPage.Backward | Reports whether the page reads the rows before its key, in reverse sort order. |
| CursorPage.FetchSize | Size plus one, to bind as LIMIT. |
| CursorPaginator | One keyset page with its neighbours' signed cursors. |
| NewCursorPaginator | Returns the CursorPaginator for a CursorPage from up to CursorPage.FetchSize rows, as the query returned them, and a function returning a row's key. Drops the extra row, puts a backward page's rows in forward order, and signs the neighbours' cursors. Fails only for a key JSON can't encode. |
| CursorPaginator.Items | The page's items in forward sort order, an empty slice rather than nil. |
| CursorPaginator.Map | Returns a CursorPaginator with each item transformed and the same cursors. |
| CursorPaginator.PerPage | The page size. |
| CursorPaginator.NextCursor | The next page's cursor and true, or false when no page follows. |
| CursorPaginator.PrevCursor | The previous page's cursor and true, or false on the first page. |
| CursorPaginator.WriteHeaders | Sets the page's headers and Link from the request's URL, as the header table lists. |
| Cursor | A decoded cursor over the endpoint's key type. |
| Cursor.Key | The boundary row's sort-key values. |
| Cursor.Backward | Reports whether the page reads the rows before Key. |
| EncodeCursor | Signs a Cursor for a scope. CursorPaginator calls it; call it directly only to issue a cursor outside a paginator. |
| DecodeCursor | Returns the Cursor a cursor holds, checked against a scope. Every failure matches ErrInvalidCursor. |
| Scope | The listing a cursor for a request URL is bound to: its path and its query parameters other than cursor and per_page, in key order. |
| HeaderLink | Link, the header's name. |
| HeaderPage | Pagination-Page, the header's name. |
| HeaderPerPage | Pagination-Per-Page, the header's name. |
| HeaderPrevPage | Pagination-Prev-Page, the header's name. |
| HeaderNextPage | Pagination-Next-Page, the header's name. |
| HeaderTotal | Pagination-Total, the header's name. |
| HeaderTotalPages | Pagination-Total-Pages, the header's name. |
| HeaderPrevCursor | Pagination-Prev-Cursor, the header's name. |
| HeaderNextCursor | Pagination-Next-Cursor, the header's name. |
| ErrPerPageTooLarge | A page size above the endpoint's cap. Renders through http/httpproblem as http/httpvalidation's failures do: a 422 with code validation_failed and one errors entry for per_page, in query, rule lte, the cap as its param. |
| ErrInvalidCursor | A cursor that doesn't decode, fails its signature, has an unknown version, was issued for another listing, or doesn't fit the key type. Renders as a 400 with code invalid_cursor, never saying which check failed. |
| ErrNoKeys | Building a Signer from a Config without keys. |
| ErrShortKey | A signing key under 32 bytes. Carries the key's position. |

## Usage

### Headers

The body is the bare list: a JSON array, or a proto response's list message. Everything else goes in headers, each sent only by the modes that know it:

| Header | Offset with a total | Simple offset | Cursor |
|--------|---------------------|---------------|--------|
| Link | first, prev, next, last | first, prev, next | prev, next |
| Pagination-Page | Yes | Yes | No |
| Pagination-Per-Page | Yes | Yes | Yes |
| Pagination-Prev-Page | When there is one | When there is one | No |
| Pagination-Next-Page | When there is one | When there is one | No |
| Pagination-Total | Yes | No | No |
| Pagination-Total-Pages | Yes | No | No |
| Pagination-Prev-Cursor | No | No | When there is one |
| Pagination-Next-Cursor | No | No | When there is one |

There's no item-count header; the body's length is the count. A page past the last of a listing with a total is an empty list with the total, no next page, and the last page as its previous page.

Link targets are query-only relative references, such as `<?status=open&per_page=10&page=3>; rel="next"`. A client resolves them against the URL it requested, so they survive a proxy or `httprouter.Mount` stripping a path prefix. They keep the request's other query parameters in their order, per_page included, with page or cursor last; first carries page=1.

Write the headers immediately before responding. If the response then fails, a 406 say, the problem response keeps them; a client reads no list from a problem, so that's harmless.

Browsers on another origin can only read these headers once the router exposes them. Add them to the server's [cors.expose_headers](../httprouter/README.md#configuration):

```toml
[api.cors]
expose_headers = [
  "Link",
  "Pagination-Page", "Pagination-Per-Page", "Pagination-Prev-Page", "Pagination-Next-Page",
  "Pagination-Total", "Pagination-Total-Pages",
  "Pagination-Prev-Cursor", "Pagination-Next-Cursor",
]
```

### Requests and failures

Embed OffsetQuery or CursorQuery in the handler's request struct beside its filters, bind and validate it as usual, then resolve it with the endpoint's default page size and cap. An absent page or per_page takes its default; a sent value below 1, 0 included, fails validation as a 422 validation_failed problem naming the field, and is never read as the default. A per_page above the cap fails the same way, with rule lte and the cap as its param, rather than serving a smaller page. A cursor that fails to decode or verify is a 400 invalid_cursor problem, never the first page; a client that gets one starts again from the first page.

### Cursors

A cursor key is the endpoint's own struct of its sort columns, and it must end in a unique column, as (created_at, id) does: without a total order, keyset pages skip or repeat rows. Its fields need json tags, since the key travels as JSON, and a cursor whose payload doesn't decode into the struct exactly, as after a field is renamed, fails as invalid_cursor.

A cursor is signed, not encrypted: its values come from a row the client already has. The signature covers the listing, the request path and its query parameters other than cursor and per_page, in any order, so a client can change the page size mid-scroll but can't move a cursor to another filter or path. The query's own WHERE still enforces tenancy and permissions.

A backward page reads in reverse sort order; NewCursorPaginator puts its rows back in forward order. A forward page from a cursor that finds no rows, because the rows after it were deleted, has no next cursor and a previous cursor from the incoming key. Comparisons are strict, so that way back starts one row past the row the incoming cursor was built from, and likewise forwards from an empty backward page. Keep the comparisons strict anyway: an inclusive one repeats a row on every ordinary page.

### Rotating keys

Each replica loads the keys list once, at startup, and re-reads only the contents of key files, at most every 30 seconds, after the platform's own secret sync delay. So a key rotates one of two ways.

Within a fixed slot, by replacing a key file's contents: the new contents are picked up within the reload interval plus the secret sync delay, without a restart. Give each key its own file, and rotate through the slots in the steps below, waiting each time until every replica has reloaded.

By editing the list: every change is a full rolling restart, finished on every replica before the next change starts.

1. Add the new key second, so every replica verifies it before any signs with it.
2. Move it first, and keep the old key listed until clients holding old cursors have moved on.
3. Remove the old key. A cursor it signed is then a 400 invalid_cursor.

Moving the new key first in one change would have replicas still on the old keys reject cursors signed by those already on the new ones. To retire a leaked key, remove it at once and accept brief invalid_cursor responses until every replica has it. [docs/pagination.md](../../docs/pagination.md) says why the headers, links and cursors are shaped this way.

### Queries

The module never writes SQL; the handler binds what a page gives it. With [sqlc](https://sqlc.dev), an offset listing with a total is a count and a LIMIT/OFFSET query:

```sql
-- name: CountOrders :one
SELECT count(*) FROM orders WHERE status = @status;

-- name: ListOrders :many
SELECT id, status, created_at FROM orders
WHERE status = @status
ORDER BY created_at, id
LIMIT @lim OFFSET @off;
```

A simple listing runs ListOrders with Page.FetchSize as its limit and no count. A keyset listing has a query per direction, comparing row values against the cursor's key, and the backward one reverses the order:

```sql
-- name: ListOrdersFirst :many
SELECT id, status, created_at FROM orders
WHERE status = @status
ORDER BY created_at, id
LIMIT @lim;

-- name: ListOrdersAfter :many
SELECT id, status, created_at FROM orders
WHERE status = @status AND (created_at, id) > (sqlc.arg(created_at), sqlc.arg(id))
ORDER BY created_at, id
LIMIT @lim;

-- name: ListOrdersBefore :many
SELECT id, status, created_at FROM orders
WHERE status = @status AND (created_at, id) < (sqlc.arg(created_at), sqlc.arg(id))
ORDER BY created_at DESC, id DESC
LIMIT @lim;
```

### Standalone

Without fx, build the Signer with New and fill the query structs from the request yourself:

```go
signer, err := httppagination.New(httppagination.Params{Config: cfg.Pagination, Logger: logger})
if err != nil {
	return err
}

// In a net/http handler, after parsing and validating page and per_page:
page, err := httppagination.OffsetQuery{Page: pageNumber, PerPage: perPage}.Resolve(20, 100)
if err != nil {
	return err // render through httpproblem.Writer
}

total, err := q.CountOrders(ctx, status)
if err != nil {
	return err
}

rows, err := q.ListOrders(ctx, db.ListOrdersParams{Status: status, Lim: int32(page.Limit()), Off: int64(page.Offset())})
if err != nil {
	return err
}

p := httppagination.NewPaginator(rows, int(total), page)
p.WriteHeaders(w.Header(), r.URL)
```

### With fx

List Module and provide its Config from the app's config, then inject the Signer into the handlers with cursor endpoints:

```go
// Config is the API server's operator config: its router's settings, with the cursor signing keys beside them.
type Config struct {
	httprouter.Config `mapstructure:",squash"`

	Pagination httppagination.Config `mapstructure:"pagination"`
}

var Module = fx.Module("api",
	httppagination.Module,
	fx.Provide(func(c Config) httppagination.Config { return c.Pagination }),
	httprouter.ProvideServer("api", func(c Config) httprouter.Config { return c.Config }, NewOrdersHandler),
)
```

In an httprouter handler, bind and validate, then hand the query to [httprouter/pagination](../httprouter/README.md#pagination), which resolves the page, runs it, writes the headers and responds:

```go
type orderKey struct {
	CreatedAt time.Time `json:"created_at"`
	ID        uuid.UUID `json:"id"`
}

type listOrdersRequest struct {
	httppagination.CursorQuery

	Status string `query:"status" validate:"required,oneof=open closed"`
}

type OrdersHandler struct {
	q     *db.Queries
	pages pagination.Pages
}

func NewOrdersHandler(q *db.Queries, signer *httppagination.Signer) *OrdersHandler {
	return &OrdersHandler{q: q, pages: pagination.Pages{Signer: signer, DefaultSize: 20, MaxSize: 100}}
}

func (h *OrdersHandler) list(c *echo.Context) error {
	var req listOrdersRequest
	if err := c.Bind(&req); err != nil {
		return err
	}

	if err := c.ValidateCtx(&req); err != nil {
		return err
	}

	fetch := func(ctx context.Context, page httppagination.CursorPage[orderKey]) ([]db.Order, error) {
		lim := int32(page.FetchSize())
		key, after := page.Key()

		switch {
		case !after:
			return h.q.ListOrdersFirst(ctx, db.ListOrdersFirstParams{Status: req.Status, Lim: lim})
		case page.Backward():
			return h.q.ListOrdersBefore(ctx, db.ListOrdersBeforeParams{Status: req.Status, CreatedAt: key.CreatedAt, ID: key.ID, Lim: lim})
		default:
			return h.q.ListOrdersAfter(ctx, db.ListOrdersAfterParams{Status: req.Status, CreatedAt: key.CreatedAt, ID: key.ID, Lim: lim})
		}
	}

	return pagination.Cursor(c, h.pages, req.CursorQuery, fetch, func(o db.Order) orderKey {
		return orderKey{CreatedAt: o.CreatedAt, ID: o.ID}
	}, pagination.Map(toOrderResponse))
}
```

To go beyond the helpers, such as another status or extra headers, write the steps yourself: resolve, run the query, build the paginator, write the headers and respond:

```go
func (h *OrdersHandler) list(c *echo.Context) error {
	var req listOrdersRequest
	if err := c.Bind(&req); err != nil {
		return err
	}

	if err := c.ValidateCtx(&req); err != nil {
		return err
	}

	page, err := req.Resolve[orderKey](c.Request(), h.pages.Signer, h.pages.DefaultSize, h.pages.MaxSize)
	if err != nil {
		return err
	}

	ctx := c.Request().Context()
	lim := int32(page.FetchSize())
	key, after := page.Key()

	var rows []db.Order

	switch {
	case !after:
		rows, err = h.q.ListOrdersFirst(ctx, db.ListOrdersFirstParams{Status: req.Status, Lim: lim})
	case page.Backward():
		rows, err = h.q.ListOrdersBefore(ctx, db.ListOrdersBeforeParams{Status: req.Status, CreatedAt: key.CreatedAt, ID: key.ID, Lim: lim})
	default:
		rows, err = h.q.ListOrdersAfter(ctx, db.ListOrdersAfterParams{Status: req.Status, CreatedAt: key.CreatedAt, ID: key.ID, Lim: lim})
	}

	if err != nil {
		return err
	}

	p, err := httppagination.NewCursorPaginator(ctx, rows, page, func(o db.Order) orderKey {
		return orderKey{CreatedAt: o.CreatedAt, ID: o.ID}
	})
	if err != nil {
		return err
	}

	p.WriteHeaders(c.Response().Header(), c.Request().URL)

	return httpnegotiation.Respond(c, http.StatusOK, p.Map(toOrderResponse).Items())
}
```
