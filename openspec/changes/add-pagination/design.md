## Context

See proposal.md for why. The starting point is Laravel Go's `pagination` package (`github.com/laravel/go-framework`, module `go.laravel.com`, tag v0.2.0 at commit 1e08ef38b3d1, MIT, Copyright (c) Laravel Holdings Inc.). It is stdlib-only, targets Go 1.27 (generic methods, `encoding/json/v2`) and splits into page maths and link building (`pagination.go`) and keyset cursors (`cursor.go`). Its `db/paginate.go` builds the count, offset and keyset queries through Laravel's `*Query` builder and checks cursor values against row fields by reflection. This repo has no query builder, and its services use sqlc or hand-written SQL over `database/sql`.

httprouter already provides what the HTTP side needs: `c.Bind` binds query values into tagged structs for GET, `c.Validate` turns tag failures into 422 `validation_failed` problems, errors render through `http/httpproblem`'s `StatusCoder` and `Coder` interfaces, `httpnegotiation.Respond` writes the body, and `cors.expose_headers` lets browsers read response headers.

## Goals / Non-Goals

**Goals:**
- One pagination contract, in headers, shared by JSON and proto responses.
- Types a store package can use without the HTTP stack in its module graph.
- Cursors a client can't forge or move between listings.

**Non-Goals:**
- Generating SQL, including the keyset `WHERE` clause.
- Laravel's JSON envelope, link windows, HTML-entity labels and Inertia scroll metadata.
- Encrypting cursor contents.
- Cursor expiry: a cursor is a position, not a credential.

## Decisions

### 1. A standalone module beside httprouter

`http/httppagination`, package `httppagination`, fx.Module name `httppagination`, starting at 0.1.0. It reads requests through plain `query` struct tags, which Echo's binder honours, and writes metadata to an `http.Header`, so it imports neither httprouter nor Echo. Its requirements are `config/configvalue` and fx; a store package importing it gains nothing of the HTTP stack, in builds or in its module graph.

`http/httprouter`, with what its tests import (Echo, httpvalidation, testify), is a test-only requirement, for the end-to-end test that binds, validates and renders through a real router. Go's pruned module graphs don't load a dependency's own requirements for a consumer that imports none of its packages, so consumers get httprouter's go.mod and nothing below it.

Alternative: a subpackage of httprouter (`http/httprouter/pagination`). Rejected: it uses nothing from httprouter, and importing any package of the httprouter module puts all of httprouter's requirements (Echo, OpenTelemetry, viper, tlsconfig) into the consumer's module graph and go.sum, against small dependency trees.

### 2. Adapt Laravel's `pagination` package, not its `db` half

Kept and adapted: `Page` and its offset maths (with Laravel's 4294967295 page ceiling, which keeps every offset within what databases take), the link builder that keeps the request's query parameters in their original order, the length-aware, simple and cursor paginators with `Items` and `Map`, and the n+1 detection of a following page. Changed: page numbers below 1 and bad cursors fail instead of falling back; the cursor is typed and signed (Decision 6); output goes to headers (Decision 4). Dropped: `MarshalJSON`, `Links()` and its windows, `OnEachSide`, `ScrollMetadata`, `WithPath` (links are query-only, built from the request's query).

Each adapted file starts with a comment carrying Laravel Holdings Inc.'s copyright line and the MIT permission notice, as MIT requires; the root `LICENSE` and the constitution's single-licence rule are untouched. Laravel's `pagination_test.go` is ported to testify and this repo's test standards, keeping the page-maths and query-string cases and dropping the JSON-shape and Inertia ones.

Alternative: a clean-room rewrite. Rejected: the link builder's ordering rules are the fiddly part worth reusing, and the notice costs one comment per file.

### 3. The caller writes and runs the SQL

The package gives a handler the numbers and keys to bind: a page's limit, offset and fetch size (limit plus one, for the simple and cursor modes), the decoded cursor key, and whether to read backwards. The handler runs its own sqlc or hand-written queries and passes the rows back. For a cursor page it also passes a function returning a row's key, from which the paginator builds the next and previous cursors from the last and first rows.

Alternative: build the keyset `WHERE` fragment. Rejected: placeholders differ by driver (`$1` against `?`), mixed sort directions need the expanded `OR` form, and sqlc queries are static. That is a query builder, and the repo's line is no ORM. The README shows the row-value comparison (`WHERE (created_at, id) > ($1, $2)`) and its reversed form for backward pages.

### 4. Metadata in headers, links as query-only references

The body is the bare list: a JSON array, or the per-resource list message a proto response needs anyway, since a proto body's top level must be a message. Navigation goes in RFC 8288 `Link` with `first`, `prev`, `next` and `last` relations; counts and positions go in `Pagination-Page`, `Pagination-Per-Page`, `Pagination-Next-Page`, `Pagination-Prev-Page`, `Pagination-Total`, `Pagination-Total-Pages`, `Pagination-Next-Cursor` and `Pagination-Prev-Cursor`, each only where the mode knows it. Names carry no `X-` prefix (RFC 6648). There's no item-count header: it would repeat the body's length and could disagree with it.

Link targets are query-only relative references (`?status=open&per_page=10&page=3`): RFC 3986 §5.2.2 resolves them against the URL the client requested, path included, so they survive a proxy that strips a prefix and `httprouter.Mount`'s `http.StripPrefix`, and the service never needs its public host or path. The page or cursor parameter is removed and appended last; `first` carries `page=1`, as Laravel's links do. A path-absolute reference (`/orders?...`) was rejected because it breaks behind any prefix.

The headers are a wire contract that isn't protobuf: an explicit exception to the rule that cross-boundary shapes are proto, recorded in `docs/pagination.md`, since the constitution keeps project-wide patterns out of per-module specs. Proto has no generics, so the alternative, a metadata envelope, would need a hand-written message per resource or `google.protobuf.Any`. `Content-Range: items 0-19/240` was rejected because caches and proxies treat range responses as byte ranges.

Headers are written before `httpnegotiation.Respond`. If `Respond` then fails (a 406, say), the problem response keeps them; that's harmless, since a client reads no list from a problem, and the README says to write them immediately before `Respond`.

### 5. Request structs and failures

Two embeddable structs, one per mode, so a request can't carry both a page number and a cursor: an offset struct with `page` and `per_page`, and a cursor struct with `cursor` and `per_page`. The numbers are pointers (`*int`, tagged `omitnil,gte=1`, with `lte=4294967295` on `page`), so an absent value (nil) reads as the default while a sent `0` fails validation; Echo's binder fills pointer fields and validator v10.30 has `omitnil`. A plain `int` would make absent and `0` the same, forcing either a 422 for every request without `page` or a silent fallback from `0` to page 1. A handler embeds one in its own request struct beside its filters, binds and validates as usual, then resolves the page with its own default and cap. The cap can't be a tag, since it varies per endpoint.

Failures the client caused are sentinels carrying a status and a code, following `httpnegotiation`'s `statusError`. `ErrInvalidCursor` renders as a 400 with code `invalid_cursor`. `ErrPerPageTooLarge` renders exactly as http/httpvalidation's failures do: a 422 with code `validation_failed` and an `errors` member holding one entry, `{"field": "per_page", "in": "query", "rule": "lte", "param": "<cap>"}`, with no message, as httpvalidation's struct validator sends none, so a client handles every `per_page` range error one way. The cap failure is an error value implementing httpproblem's `StatusCoder`, `Coder` and `Extender` and matching `ErrPerPageTooLarge` with `errors.Is`; it builds the member itself rather than importing httpvalidation, which would pull go-playground/validator and protovalidate into store packages. A distinct `per_page_too_large` code was rejected: it would make clients handle one field's range errors two ways. Every cursor failure (bad base64, unknown version, bad signature, another scope, a payload that doesn't decode into the endpoint's key type) is the same `ErrInvalidCursor`, so the client learns nothing about which check failed.

### 6. Cursor format

```
base64url, no padding:
+---------+---------------------------------+------------------------+
| version | payload                         | tag                    |
| 1 byte  | JSON {"k": <K>, "d": "next"}    | HMAC-SHA256, 32 bytes  |
+---------+---------------------------------+------------------------+
tag = HMAC-SHA256(key, version || len(scope) as 4-byte big-endian || scope || payload)
```

- The key is the caller's own type `K` (a struct of its sort columns), which must end in a unique column, as `(created_at, id)` does: without a total order, keyset pages skip or repeat rows, and the README says so. It's encoded and decoded with `encoding/json/v2`, so a decoded cursor's fields bind straight into the query. A payload that doesn't decode into `K` is invalid. This replaces Laravel's `map[string]any` keyed by column and its reflection checks.
- The scope is signed but never sent. It is the request path plus its query parameters other than `cursor` and `per_page`, encoded in key order (`url.Values.Encode`), so parameter order doesn't matter and a client can change page size mid-scroll. Prefixing its length keeps the scope and payload boundaries unambiguous.
- The tag is checked with `hmac.Equal`, in constant time.
- A forward page read from a cursor that returns no rows has no next cursor, and its previous cursor reverses the incoming cursor's key, so a client whose rows were deleted can go back. A backward page given no extra row is the first page: no previous cursor, and a next cursor from its last row, or from the incoming cursor's key, reversed, when it has no rows. Because comparisons are strict, the way back from an empty page starts one row past the row the incoming cursor was built from; that's acceptable for a rare case, and the README says so, so nobody turns it into an inclusive comparison.
- The signer is non-generic and holds the keys; encoding and decoding are generic functions over `K`, so one signer serves every endpoint's key type.
- Not encrypted: the values come from a row the client has already received. Signing stops forged positions and cross-listing reuse; the query's own `WHERE` still enforces tenancy and permissions.
- Per-request cost: one HMAC over about 100 bytes (under a microsecond) and one small JSON decode; during rotation, one HMAC per key tried.

Alternatives: Laravel's unsigned cursor (relies on reflection to reject bad values, and a cursor moves freely between listings); AEAD such as AES-GCM or a Branca token (adds only secrecy, which nothing needs); a key-ID byte (unneeded while trying two or three keys is cheap).

### 7. Keys from operator config through configvalue

`Config` has `Keys []configvalue.Bytes` (`mapstructure:"keys"`, `validate:"required,min=1"`). The signer opens all the keys as one `configvalue.Reloader` through `configvalue.Open`. Its parse function rejects an empty list with `ErrNoKeys` (reachable only through `New` without config validation) and a key under 32 bytes with `ErrShortKey`, so startup fails on a short literal or file. A refresh reruns the same parse and keeps the last good value when it fails, so a short key rotated into a file leaves the keys in use in place; no `Check` option is needed. The first key signs; every key verifies.

Key bytes are used exactly as given: a literal's text, or a file's whole contents, trailing newline included, with no base64 decoding. The README's Configuration row says so, so replicas configured differently (a literal on one, a file on another) don't disagree.

Rotation takes two steps, because each replica re-reads its files only after the reload interval (`configvalue.DefaultInterval`, 30 seconds) on top of the platform's secret sync delay: add the new key second, wait for both, then move it first. A one-step swap would have replicas that haven't reloaded reject cursors signed by those that have. Removing a leaked key at once accepts brief 400s instead. The README and `docs/pagination.md` describe both.

`Module` provides the signer from `New(Params{Config, Logger})`, a singleton; `New` also works without fx. The reloader re-reads files lazily on `Get`, so the signer needs no lifecycle hooks and has no runner. `configvalue` is required at its published v0.2.0.

Alternative: the app opens the keys and passes bytes. Rejected: the constitution sends secrets through `configvalue`, opened by the module that uses them, and rotation would otherwise be each app's problem.

## Risks / Trade-offs

- [Clients that only read bodies, including some generated SDKs, miss the metadata] → The README documents the headers, and an OpenAPI document can declare them as response headers.
- [Cross-origin browsers can't read the headers by default] → The README lists the headers to add to `cors.expose_headers`.
- [A leaked signing key lets clients forge positions] → Positions only: the query's `WHERE` still enforces scope and permissions. Remove the leaked key at once and accept brief `invalid_cursor` responses while replicas reload.
- [Removing a key invalidates cursors in flight] → Keep the old key listed until clients have moved on; a failed cursor is a 400, and clients restart from the first page.
- [Count queries are slow on large tables] → The simple and cursor modes need no count.
- [The adapted code diverges from Laravel Go, which is in beta] → It's a fork of v0.2.0 (commit 1e08ef38b3d1), named in each file's header comment; no upstream tracking.

## Migration Plan

Additive: a new module, and no existing module changes. It requires published versions of `config/configvalue` (v0.2.0) and, for tests, `http/httprouter` (v0.9.0), so it releases alone in one pull request; merging publishes `http/httppagination/v0.1.0`.

At archive, roll the durable rationale (headers over a body envelope and the proto exception; signed, scope-bound, unencrypted cursors) into `docs/pagination.md` if it has drifted from what the change wrote there.
