## Why

Every list endpoint a service built on this library exposes needs pagination, and today each would hand-roll page parsing, limit and offset maths, cursor encoding and next/previous links. Laravel Go (`go.laravel.com`, MIT, beta) ships a stdlib-only `pagination` package that solves the fiddly parts well: page maths, link building that keeps the request's query string, and keyset cursors. Its SQL half is bound to Laravel's query builder, which doesn't fit services that use sqlc or hand-written SQL over `database/sql`, and its JSON envelope is a Laravel and Inertia frontend contract. Adapting the useful half now, before the first list endpoints land, gives every service one pagination contract.

## What Changes

- New module `http/httppagination` (`go.saifmahmud.name/pkg/http/httppagination`), starting at 0.1.0, adapted from Laravel Go's `pagination` package. It requires neither httprouter nor Echo, so a store package can use its types without building the HTTP stack or pulling it into its module graph.
- **Three modes**, each taking the rows the caller's own query returned:
  - offset with a total (the caller runs a count and a `LIMIT`/`OFFSET` query),
  - simple offset (the caller fetches one row more than a page to learn whether another follows, with no count),
  - cursor, or keyset (the caller filters past a typed cursor key and fetches one row more than a page).
- **The module never writes SQL.** It gives the caller the limit, the offset and the typed cursor key to bind as query parameters; each service keeps its own queries.
- **Request parsing:** embeddable query structs for offset and cursor requests, bound by httprouter's `c.Bind` from `page`, `per_page` and `cursor`, with validate tags for value shape; an absent value takes the default, while a sent `0` fails. The page size has a per-endpoint default and cap given by the handler. A page size above the cap fails as the same 422 `validation_failed` shape http/httpvalidation renders, and a cursor that fails to decode or verify fails as a 400; neither is clamped or reset to the first page.
- **Metadata in response headers, not the body.** The body is the bare list. Navigation goes in an RFC 8288 `Link` header (`first`, `prev`, `next`, `last`, as the mode allows), with query-only relative references that keep the request's other query parameters and survive a proxy stripping a path prefix. Counts and positions go in `Pagination-Page`, `Pagination-Per-Page`, `Pagination-Next-Page`, `Pagination-Prev-Page`, `Pagination-Total`, `Pagination-Total-Pages`, `Pagination-Next-Cursor` and `Pagination-Prev-Cursor`, each sent only where its mode knows it. No item-count header: it would repeat the body's length.
- **Signed cursors.** A cursor is versioned, signed with HMAC-SHA256 and not encrypted: it holds sort-key values from a row the client has already received. The signature also covers the listing's scope (the request path and query, without `cursor` and `per_page`), so a cursor issued for one listing fails on another. Keys come from operator config as an ordered list: the first signs, every key verifies, so rotation needs no format change. File-backed keys are re-read as they rotate.
- **fx wiring:** a `Module` named `httppagination` provides the signer from the module's `Config`; a plain constructor builds it without fx.
- **What isn't carried from Laravel Go:** its `db` and `model` paginate methods (bound to its query builder), its JSON envelope, HTML-entity link labels, numbered link windows and Inertia scroll metadata, and its silent fallbacks (a page below 1 read as 1, a bad cursor read as the first page).
- Adapted files carry Laravel Holdings Inc.'s MIT copyright notice in a header comment, as the MIT licence requires; the repo's root `LICENSE` is unchanged. Laravel Go's pagination tests are ported to this repo's test standards, keeping the cases that match this behaviour.
- The root README gains a Modules row, and `go.work` registers the module.

## Capabilities

### New Capabilities

- `httppagination`: offset pages with and without a total and keyset cursor pages over caller-written SQL; request parsing with defaults for absent values and a per-endpoint page-size cap; the `Link` and `Pagination-*` response headers with query-only links; signed, scope-bound cursors, empty and backward cursor pages; signing-key configuration and rotation; and the failures that render as problem details.

### Modified Capabilities

None.

## Impact

- **`http/httppagination` (new module):** all of its exported API is new. Its exposure shapes are a singleton signer (`Module` provides it from `Config`, with a plain constructor beside it) and plain generic functions and value types for the query structs, paginators and cursors. It has a `Module` and a `Config` and no runner.
- **Other modules:** none touched. httprouter apps use it through `c.Bind`, `c.Validate` and `httpnegotiation.Respond` as they stand; its errors render through `http/httpproblem`'s existing interfaces.
- **New dependencies:** in-repo, it requires `config/configvalue` (keys) and fx. Its tests also require `http/httpproblem` and `github.com/go-playground/validator/v10` (already used by `httpvalidation`), which consumers' module graphs gain but never build. Signing uses the standard library's `crypto/hmac` and `crypto/sha256`; cursors encode with `encoding/json/v2`.
- **Operators:** an app listing the Module must configure at least one signing key. Browser clients on another origin can only read the pagination headers once the operator lists them in httprouter's `cors.expose_headers`.
- **Docs and repo files:** `http/httppagination/README.md`, `docs/pagination.md` (why metadata lives in headers and why cursors are signed), the root `README.md` Modules row and `go.work`.
- **Release:** one pull request; merging publishes `http/httppagination/v0.1.0`.
