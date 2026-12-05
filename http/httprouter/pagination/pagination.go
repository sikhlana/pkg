// Package pagination paginates httprouter list handlers over http/httppagination, one helper per mode: Offset, with a
// count, Simple, without one, and Cursor, over signed keyset cursors. A handler binds and validates its own request
// struct, embedding httppagination.OffsetQuery or httppagination.CursorQuery, then calls one helper last, passing its
// queries. The helper resolves the page with the endpoint's Pages, runs the queries, writes the Link and Pagination-*
// headers, and responds with status 200 through httpnegotiation.Respond. Every error it meets is returned unchanged,
// so it renders as any handler's error does.
package pagination
