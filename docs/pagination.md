# Pagination

http/httppagination pages list endpoints over SQL each service writes itself. [http/httppagination/README.md](../http/httppagination/README.md) lists the headers, the config and the API. This page says why the contract is shaped the way it is.

## Metadata in headers, not the body

A list response's body is the bare list, and everything about the page (its links, its number and size, the total, the cursors) goes in the Link and Pagination-* headers. One contract then serves JSON and protobuf alike. A proto body's top level must be a message, so a proto list response is already a per-resource list message; proto has no generics, so a metadata envelope would need a hand-written message per resource, or google.protobuf.Any. Headers carry the same metadata for every resource and every codec, and httpnegotiation.Respond writes the body unchanged.

That makes the headers a wire contract that isn't protobuf: an explicit exception to the rule that shapes crossing a service boundary are proto contracts. It's confined to these names, which never change meaning between modes; a mode that doesn't know a value leaves its header out rather than sending a placeholder.

There's no item-count header: it would repeat the body's length and could disagree with it. The names carry no X- prefix, as RFC 6648 advises. Content-Range: items 0-19/240 was rejected, because caches and proxies treat range responses as byte ranges.

## Links are query-only references

Every Link target is a relative reference holding only a query, such as ?status=open&page=3. RFC 3986 §5.2.2 resolves it against the URL the client requested, path included. A service behind a proxy that strips a path prefix, or mounted under one with httprouter.Mount, never sees the prefix, and a query-only reference doesn't need it: the client puts it back. The service never needs to know its public host or path either. A path-absolute reference, /orders?page=3, breaks behind any prefix.

The links keep the request's other query parameters in their order, empty values included, so a client sees the filters it sent, and a cursor link lands in the same listing scope the cursor was signed for.

## Cursors are signed, scope-bound and unencrypted

A keyset cursor holds the sort-key values of a row the client has already received, so there's nothing in it to hide, and encrypting it (AES-GCM, a Branca token) would add only secrecy. What a cursor needs is integrity. Unsigned, a client could forge any position, and the server would have to check every value against the key's columns by reflection, as Laravel's does, to reject a malformed one. Signed with HMAC-SHA256, a cursor the server didn't issue fails before its payload is read, and the payload decodes straight into the endpoint's typed key.

The signature also covers the listing's scope: the request path and its query parameters other than cursor and per_page, in key order. The scope isn't sent; the server rebuilds it from the request. A cursor issued for /orders?status=open then fails on /orders?status=closed or /invoices, rather than seeking into a listing it wasn't built for, while a client can still reorder parameters or change its page size mid-scroll. Signing positions isn't access control: the query's own WHERE still enforces tenancy and permissions, so a leaked key lets a client forge positions and nothing more.

Every cursor failure is the same 400 invalid_cursor, so a client learns nothing about which check failed, and none falls back to the first page: a client that silently restarts a scroll would show duplicate rows. Cursors don't expire; a cursor is a position, not a credential.

## Rotation takes three steps

The first key signs and every key verifies, so a rotation needs no format change and no key-ID byte while trying two or three keys stays cheap. But replicas don't see a new key together. The keys list is read once, at startup, so editing it reaches each replica only as a rolling restart replaces it; a key file's contents are re-read in place, but only once the reload interval has passed, on top of the platform's secret sync delay. Either way, a new key swapped in at once would be signing on replicas that have it while those that don't reject its cursors. So the new key is added second first, which every replica can verify before any signs with it, moved first only once all have it, and its predecessor removed last. Each step is finished on every replica, a completed rolling restart or a passed reload interval, before the next starts. Removing a leaked key at once is the exception: brief invalid_cursor responses until every replica has the change are the price of revoking it.
