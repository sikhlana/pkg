# Pagination

http/httppagination pages list endpoints over SQL each service writes itself. [http/httppagination/README.md](../http/httppagination/README.md) lists the headers and the API. This page says why the contract is shaped the way it is.

## Metadata in headers, not the body

A list response's body is the bare list, and everything about the page (its links, its number and size, the total, the cursors) goes in the Link and Pagination-* headers. One contract then serves JSON and protobuf alike. A proto body's top level must be a message, so a proto list response is already a per-resource list message; proto has no generics, so a metadata envelope would need a hand-written message per resource, or google.protobuf.Any. Headers carry the same metadata for every resource and every codec, and httpnegotiation.Respond writes the body unchanged.

That makes the headers a wire contract that isn't protobuf: an explicit exception to the rule that shapes crossing a service boundary are proto contracts. It's confined to these names, which never change meaning between modes; a mode that doesn't know a value leaves its header out rather than sending a placeholder.

There's no item-count header: it would repeat the body's length and could disagree with it. The names carry no X- prefix, as RFC 6648 advises. Content-Range: items 0-19/240 was rejected, because caches and proxies treat range responses as byte ranges.

## Links are query-only references

Every Link target is a relative reference holding only a query, such as ?status=open&page=3. RFC 3986 §5.2.2 resolves it against the URL the client requested, path included. A service behind a proxy that strips a path prefix, or mounted under one with httprouter.Mount, never sees the prefix, and a query-only reference doesn't need it: the client puts it back. The service never needs to know its public host or path either. A path-absolute reference, /orders?page=3, breaks behind any prefix.

The links keep the request's other query parameters in their order, empty values included, so a client sees the filters it sent, and a cursor link lands in the same listing scope the cursor was signed for.

## Cursors are signed, scope-bound and unencrypted

A keyset cursor holds the sort-key values of a row the client has already received, so there's nothing in it to hide, and encrypting it would add only secrecy. What a cursor needs is integrity. Unsigned, a client could forge any position, and the server would have to check every value against the key's columns by reflection, as Laravel's does, to reject a malformed one. Signed, a cursor the server didn't issue fails before its payload is read, and the payload decodes straight into the endpoint's typed key.

Cursors are signed by the app's [crypt](../crypt/README.md) keyring rather than keys of their own, so an app keeps one operator key list and one signing path. A cursor is a crypt token, signed for the fixed purpose `httppagination` with no expiry. crypt binds every token to its purpose, so a token the app signs for anything else fails as a cursor, and a cursor can't be replayed into another use. It's a wire constant, so it never changes; the README reserves it so the app doesn't sign its own tokens under it.

The signature also covers the listing's scope: the request path and its query parameters other than cursor and per_page, in key order. The scope isn't sent; the payload carries its SHA-256, and the server rebuilds the scope from the request and compares. The scope isn't the purpose, because crypt sends the purpose in the token's `aud`, which would put the path and every filter value on the wire and grow the cursor with the query string. The hash sits inside the signed payload, so only the server can produce one that matches, and a plain comparison is enough. A cursor issued for /orders?status=open then fails on /orders?status=closed or /invoices, rather than seeking into a listing it wasn't built for, while a client can still reorder parameters or change its page size mid-scroll. Signing positions isn't access control: the query's own WHERE still enforces tenancy and permissions, so a leaked key lets a client forge positions and nothing more.

A crypt token is longer than a bare MAC: by estimate two to four times the old format, a few hundred characters, from the JWS header with its key ID, crypt's base64 of the payload inside the claims, and the scope hash. URLs and headers allow kilobytes, so that's not worth a compact signing primitive on crypt for one caller.

Every cursor failure is the same 400 invalid_cursor, so a client learns nothing about which check failed, and none falls back to the first page: a client that silently restarts a scroll would show duplicate rows. Cursors don't expire; a cursor is a position, not a credential.

## Rotation follows crypt's keys

Cursor signing rotates with crypt's key list: the first key signs and every listed key verifies, so a cursor signed under the previous key keeps working while that key stays listed, and fails as invalid_cursor once it's removed. Replicas don't see a new key together, so the new key is added second, moved first once every replica has it, and its predecessor removed last; [crypt's README](../crypt/README.md#rotating-keys) gives the steps. Removing a leaked key at once is the exception: brief invalid_cursor responses until every replica has the change are the price of revoking it.
