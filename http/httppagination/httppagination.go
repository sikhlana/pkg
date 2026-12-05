// Package httppagination paginates list endpoints over SQL the caller writes and runs: offset pages with a total,
// simple offset pages that fetch one row more than a page instead of counting, and keyset cursor pages. It reads the
// page number, page size and cursor from embeddable query structs, gives the handler the limit, offset or typed cursor
// key to bind into its own query, and writes navigation and counts to the response's Link and Pagination-* headers,
// so the body is the bare list. Cursors are signed with keys from operator config and bound to the listing they were
// issued for. The package imports neither httprouter nor Echo, so a store package can use its types without building
// the HTTP stack.
package httppagination
