package httppagination

import (
	"net/http"

	"go.saifmahmud.name/pkg/crypt"
)

// CursorQuery is a cursor request's cursor and page size, bound from the cursor and per_page query parameters. Embed
// it in a handler's request struct beside its filters, bind and validate that struct, then call Resolve with the
// endpoint's key type, default and cap. No cursor means the first page; an absent page size takes the default, and
// one sent, 0 included, fails validation when it's below 1.
type CursorQuery struct {
	// Cursor is the opaque cursor from a previous page's headers or links, empty for the first page.
	Cursor string `query:"cursor"`

	// PerPage is the page size, nil when the request didn't send one.
	PerPage *int `query:"per_page" validate:"omitnil,gte=1"`
}

// Resolve returns the page r asks for, with defaultSize items when it sent no page size, decoding its cursor into K
// with k against r's Scope. A page size above maxSize fails with an error matching ErrPerPageTooLarge, and a cursor
// that fails to decode or verify with one matching ErrInvalidCursor; neither is read as the first page. Call it after
// validating, which rejects page sizes below 1.
func (q CursorQuery) Resolve[K any](
	r *http.Request,
	k *crypt.Keyring,
	defaultSize, maxSize int,
) (CursorPage[K], error) {
	size, err := resolveSize(q.PerPage, defaultSize, maxSize)
	if err != nil {
		return CursorPage[K]{}, err
	}

	page := CursorPage[K]{Size: size, keyring: k, scope: Scope(r.URL)}

	if q.Cursor == "" {
		return page, nil
	}

	c, err := DecodeCursor[K](r.Context(), k, page.scope, q.Cursor)
	if err != nil {
		return CursorPage[K]{}, err
	}

	page.cursor = &c

	return page, nil
}

// CursorPage is one cursor page, as CursorQuery.Resolve returns it: how many items it holds and where it starts. Bind
// its FetchSize as the query's LIMIT and, when it has a key, filter past it: rows after the key in sort order, or,
// when Backward reports true, rows before it in reverse sort order.
type CursorPage[K any] struct {
	// Size is the most items the page holds.
	Size int

	cursor  *Cursor[K]
	keyring *crypt.Keyring
	scope   string
}

// Key returns the sort-key values the page starts after and true, or false on the first page, which reads from the
// start.
func (p CursorPage[K]) Key() (K, bool) {
	if p.cursor == nil {
		var zero K

		return zero, false
	}

	return p.cursor.Key, true
}

// Backward reports whether the page reads the rows before its key, in reverse sort order.
func (p CursorPage[K]) Backward() bool {
	return p.cursor != nil && p.cursor.Backward
}

// FetchSize returns the rows to read: Size plus one, the extra row telling whether another page follows in the
// direction read.
func (p CursorPage[K]) FetchSize() int {
	return p.Size + 1
}
