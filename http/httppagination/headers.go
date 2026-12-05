package httppagination

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// The response headers a paginator writes.
const (
	HeaderLink       = "Link"
	HeaderPage       = "Pagination-Page"
	HeaderPerPage    = "Pagination-Per-Page"
	HeaderNextPage   = "Pagination-Next-Page"
	HeaderPrevPage   = "Pagination-Prev-Page"
	HeaderTotal      = "Pagination-Total"
	HeaderTotalPages = "Pagination-Total-Pages"
	HeaderNextCursor = "Pagination-Next-Cursor"
	HeaderPrevCursor = "Pagination-Prev-Cursor"
)

// WriteHeaders sets h's Pagination-Page, Pagination-Per-Page, Pagination-Total and Pagination-Total-Pages, plus
// Pagination-Prev-Page and Pagination-Next-Page when those pages exist, and adds a Link value, beside any already set,
// with first and last, and prev and next when they exist, built from u, the request's URL. Write them immediately
// before the body.
func (p *Paginator[T]) WriteHeaders(h http.Header, u *url.URL) {
	l := newLinks(u, paramPage)
	prev, hasPrev := p.PrevPage()
	next, hasNext := p.NextPage()

	h.Set(HeaderPage, strconv.Itoa(p.CurrentPage()))
	h.Set(HeaderPerPage, strconv.Itoa(p.PerPage()))
	h.Set(HeaderTotal, strconv.Itoa(p.Total()))
	h.Set(HeaderTotalPages, strconv.Itoa(p.LastPage()))
	setPage(h, HeaderPrevPage, prev, hasPrev)
	setPage(h, HeaderNextPage, next, hasNext)

	var rels linkHeader

	rels.add("first", l.url("1"), true)
	rels.add("prev", l.url(strconv.Itoa(prev)), hasPrev)
	rels.add("next", l.url(strconv.Itoa(next)), hasNext)
	rels.add("last", l.url(strconv.Itoa(p.LastPage())), true)
	rels.set(h)
}

// WriteHeaders sets h's Pagination-Page and Pagination-Per-Page, plus Pagination-Prev-Page and Pagination-Next-Page
// when those pages exist, and adds a Link value, beside any already set, with first, and prev and next when they exist,
// built from u, the request's URL. Without a total, it sends no Pagination-Total, Pagination-Total-Pages or last link.
// Write them immediately before the body.
func (p *SimplePaginator[T]) WriteHeaders(h http.Header, u *url.URL) {
	l := newLinks(u, paramPage)
	prev, hasPrev := p.PrevPage()
	next, hasNext := p.NextPage()

	h.Set(HeaderPage, strconv.Itoa(p.CurrentPage()))
	h.Set(HeaderPerPage, strconv.Itoa(p.PerPage()))
	setPage(h, HeaderPrevPage, prev, hasPrev)
	setPage(h, HeaderNextPage, next, hasNext)

	var rels linkHeader

	rels.add("first", l.url("1"), true)
	rels.add("prev", l.url(strconv.Itoa(prev)), hasPrev)
	rels.add("next", l.url(strconv.Itoa(next)), hasNext)
	rels.set(h)
}

// WriteHeaders sets h's Pagination-Per-Page, plus Pagination-Prev-Cursor and Pagination-Next-Cursor when those cursors
// exist, and adds a Link value, beside any already set, with prev and next when they exist, built from u, the request's
// URL. It sends no page numbers, total, or first or last link. Write them immediately before the body.
func (p *CursorPaginator[T]) WriteHeaders(h http.Header, u *url.URL) {
	l := newLinks(u, paramCursor)
	prev, hasPrev := p.PrevCursor()
	next, hasNext := p.NextCursor()

	h.Set(HeaderPerPage, strconv.Itoa(p.size))

	if hasPrev {
		h.Set(HeaderPrevCursor, prev)
	}

	if hasNext {
		h.Set(HeaderNextCursor, next)
	}

	var rels linkHeader

	rels.add("prev", l.url(prev), hasPrev)
	rels.add("next", l.url(next), hasNext)
	rels.set(h)
}

// setPage sets h's key to page when it exists.
func setPage(h http.Header, key string, page int, exists bool) {
	if exists {
		h.Set(key, strconv.Itoa(page))
	}
}

// linkHeader collects an RFC 8288 Link header's links.
type linkHeader []string

// add appends a link to target with relation rel when exists.
func (l *linkHeader) add(rel, target string, exists bool) {
	if exists {
		*l = append(*l, "<"+target+`>; rel="`+rel+`"`)
	}
}

// set adds the links to h's Link header, when there are any, beside any links already there.
func (l *linkHeader) set(h http.Header) {
	if len(*l) > 0 {
		h.Add(HeaderLink, strings.Join(*l, ", "))
	}
}
