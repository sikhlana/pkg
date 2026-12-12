// Adapted from Laravel Go's pagination package, go.laravel.com v0.2.0 (commit 1e08ef38b3d1), under its MIT licence:
//
// Copyright (c) Laravel Holdings Inc.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated
// documentation files (the "Software"), to deal in the Software without restriction, including without limitation the
// rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to
// permit persons to whom the Software is furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all copies or substantial portions of
// the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE
// WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR
// OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package httppagination

import (
	"context"
	"slices"
)

// CursorPaginator is one keyset page of items with the cursors of its neighbours, built from up to one row more than
// a page that a handler's keyset query returned. Its WriteHeaders sends the page size and the cursors.
type CursorPaginator[T any] struct {
	items []T
	size  int
	next  string
	prev  string
}

// NewCursorPaginator returns the paginator for page from up to page.FetchSize() rows, as the query returned them, in
// reverse sort order for a backward page, and key, which returns a row's sort-key values. It drops the extra row,
// returns a backward page's rows in forward sort order, and signs the neighbours' cursors:
//
//   - a next cursor from the last row when the extra row was present or the page was read backwards, or, for an empty
//     backward page, from page's own key;
//   - a previous cursor from the first row on every page read from a cursor except a backward page without the extra
//     row, which is the first page, or, for an empty forward page, from page's own key.
//
// It fails for a key JSON can't encode, or when the page's keyring fails to sign.
func NewCursorPaginator[T, K any](
	ctx context.Context,
	rows []T,
	page CursorPage[K],
	key func(T) K,
) (*CursorPaginator[T], error) {
	size := max(page.Size, 1)
	hasMore := len(rows) > size

	if hasMore {
		rows = rows[:size]
	}

	from, fromCursor := page.Key()
	backward := page.Backward()

	if backward {
		rows = slices.Clone(rows)

		slices.Reverse(rows)
	}

	p := &CursorPaginator[T]{items: nonNil(rows), size: size}

	// edge returns the cursor from the row at i, or from the incoming cursor's key when the page has no rows.
	edge := func(i int, back bool) *Cursor[K] {
		if len(rows) == 0 {
			return &Cursor[K]{Key: from, Backward: back}
		}

		return &Cursor[K]{Key: key(rows[i]), Backward: back}
	}

	var next, prev *Cursor[K]

	switch {
	case backward:
		next = edge(len(rows)-1, false)

		if hasMore {
			prev = edge(0, true)
		}
	default:
		if hasMore {
			next = edge(len(rows)-1, false)
		}

		if fromCursor {
			prev = edge(0, true)
		}
	}

	var err error

	if p.next, err = encodeIf(ctx, page, next); err != nil {
		return nil, err
	}

	if p.prev, err = encodeIf(ctx, page, prev); err != nil {
		return nil, err
	}

	return p, nil
}

// encodeIf returns c encoded for page's scope, or the empty string when c is nil.
func encodeIf[K any](ctx context.Context, page CursorPage[K], c *Cursor[K]) (string, error) {
	if c == nil {
		return "", nil
	}

	return EncodeCursor(ctx, page.keyring, page.scope, *c)
}

// Items returns the page's items in forward sort order, an empty slice rather than nil for an empty page, so it
// encodes as an empty list.
func (p *CursorPaginator[T]) Items() []T {
	return p.items
}

// Map returns a paginator with each item transformed by fn and the same cursors.
func (p *CursorPaginator[T]) Map[U any](fn func(T) U) *CursorPaginator[U] {
	return &CursorPaginator[U]{items: mapItems(p.items, fn), size: p.size, next: p.next, prev: p.prev}
}

// PerPage returns the most items a page holds.
func (p *CursorPaginator[T]) PerPage() int {
	return p.size
}

// NextCursor returns the next page's cursor and true, or false when no page follows.
func (p *CursorPaginator[T]) NextCursor() (string, bool) {
	return p.next, p.next != ""
}

// PrevCursor returns the previous page's cursor and true, or false on the first page.
func (p *CursorPaginator[T]) PrevCursor() (string, bool) {
	return p.prev, p.prev != ""
}
