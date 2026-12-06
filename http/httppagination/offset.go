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

// Paginator is one offset page of items out of a known total, built from the rows a handler's LIMIT and OFFSET query
// returned and the count its count query returned. Its WriteHeaders sends the page's position and links.
type Paginator[T any] struct {
	items []T
	total int
	page  Page
}

// NewPaginator returns the paginator for page holding items, out of total matching rows. Pass at most page.Limit()
// items.
func NewPaginator[T any](items []T, total int, page Page) *Paginator[T] {
	return &Paginator[T]{items: nonNil(items), total: max(total, 0), page: normalise(page)}
}

// Items returns the page's items, an empty slice rather than nil for an empty page, so it encodes as an empty list.
func (p *Paginator[T]) Items() []T {
	return p.items
}

// Map returns a paginator with each item transformed by fn and the same position.
func (p *Paginator[T]) Map[U any](fn func(T) U) *Paginator[U] {
	return &Paginator[U]{items: mapItems(p.items, fn), total: p.total, page: p.page}
}

// CurrentPage returns the page's 1-based number.
func (p *Paginator[T]) CurrentPage() int {
	return p.page.Number
}

// PerPage returns the most items a page holds.
func (p *Paginator[T]) PerPage() int {
	return p.page.Size
}

// Total returns the number of matching rows across every page.
func (p *Paginator[T]) Total() int {
	return p.total
}

// LastPage returns the last page's number, 1 when nothing matches.
func (p *Paginator[T]) LastPage() int {
	return max((p.total+p.page.Size-1)/p.page.Size, 1)
}

// PrevPage returns the page before this one and true, or false on the first page. A page past the last has the last
// page before it, so a client that overshoots lands on rows.
func (p *Paginator[T]) PrevPage() (int, bool) {
	if p.page.Number <= 1 {
		return 0, false
	}

	return min(p.page.Number-1, p.LastPage()), true
}

// NextPage returns the page after this one and true, or false on the last page and past it.
func (p *Paginator[T]) NextPage() (int, bool) {
	if p.page.Number >= p.LastPage() {
		return 0, false
	}

	return p.page.Number + 1, true
}

// SimplePaginator is one offset page of items without a total, built from up to one row more than a page that a
// handler's LIMIT and OFFSET query returned: the extra row tells whether another page follows, and is dropped. Its
// WriteHeaders sends the page's position and links.
type SimplePaginator[T any] struct {
	items   []T
	hasMore bool
	page    Page
}

// NewSimplePaginator returns the paginator for page from up to page.FetchSize() rows. It reports a next page exactly
// when the rows hold more than page.Size, and keeps only the first page.Size.
func NewSimplePaginator[T any](rows []T, page Page) *SimplePaginator[T] {
	page = normalise(page)
	hasMore := len(rows) > page.Size

	if hasMore {
		rows = rows[:page.Size]
	}

	return &SimplePaginator[T]{items: nonNil(rows), hasMore: hasMore, page: page}
}

// Items returns the page's items, an empty slice rather than nil for an empty page, so it encodes as an empty list.
func (p *SimplePaginator[T]) Items() []T {
	return p.items
}

// Map returns a paginator with each item transformed by fn and the same position.
func (p *SimplePaginator[T]) Map[U any](fn func(T) U) *SimplePaginator[U] {
	return &SimplePaginator[U]{items: mapItems(p.items, fn), hasMore: p.hasMore, page: p.page}
}

// CurrentPage returns the page's 1-based number.
func (p *SimplePaginator[T]) CurrentPage() int {
	return p.page.Number
}

// PerPage returns the most items a page holds.
func (p *SimplePaginator[T]) PerPage() int {
	return p.page.Size
}

// PrevPage returns the page before this one and true, or false on the first page. Without a total, a page past the
// end has the page before it as its previous page.
func (p *SimplePaginator[T]) PrevPage() (int, bool) {
	if p.page.Number <= 1 {
		return 0, false
	}

	return p.page.Number - 1, true
}

// NextPage returns the page after this one and true when the rows held an extra row, or false.
func (p *SimplePaginator[T]) NextPage() (int, bool) {
	if !p.hasMore {
		return 0, false
	}

	return p.page.Number + 1, true
}

// normalise returns page with its number and size within range, as Page.Offset reads them.
func normalise(page Page) Page {
	return Page{Number: min(max(page.Number, 1), maxPage), Size: max(page.Size, 1)}
}

// nonNil returns items, or an empty slice for nil.
func nonNil[T any](items []T) []T {
	if items == nil {
		return []T{}
	}

	return items
}

// mapItems returns items with each transformed by fn.
func mapItems[T, U any](items []T, fn func(T) U) []U {
	mapped := make([]U, len(items))

	for i, item := range items {
		mapped[i] = fn(item)
	}

	return mapped
}
