## Why

A paginated httprouter handler written against `http/httppagination` today spends about a third of its lines on plumbing that's the same in every list endpoint: resolving the page from the query with the endpoint's default and cap, building the paginator from the rows, writing the `Link` and `Pagination-*` headers and responding through httpnegotiation. httppagination's own README example runs to about 45 lines for one cursor endpoint. httppagination stays free of HTTP frameworks by design, so the helper belongs in httprouter, the layer that already sits on Echo and httpnegotiation.

## What Changes

- New package `http/httprouter/pagination` in the httprouter module, with one helper per httppagination mode:
  - **`Offset`**: runs the handler's count function, then its list function for the resolved page, and skips the list query when the page is past the last.
  - **`Simple`**: runs the handler's list function with no count, passing a page whose fetch size is one more than the page size, and reports a next page when the extra row comes back.
  - **`Cursor`**: runs the handler's fetch function for the resolved cursor page, and builds the neighbouring cursors with the handler's key function.
  - Each helper resolves the page from the query struct the handler bound and validated, writes the pagination headers, and responds with status 200 through `httpnegotiation.Respond`. Every error is returned unchanged, so it renders as it does today.
- **`Pages`**: a plain struct of one endpoint's paging settings (the cursor signer, the default page size and the cap), built once in the handler's constructor. Every helper panics on unusable page sizes, and `Cursor` on a missing signer, since those are wiring mistakes.
- **Response body options** (variadic): without an option, the body is the page's rows as they are. **`Body`** builds the body from the whole page, such as a proto list message. **`Map`** maps the rows one by one, the JSON shorthand. When several are given, the last wins.
- The handler keeps binding and validating its own request struct and owns its queries, including the first, after and before keyset queries static sqlc queries need.
- httppagination's README "With fx" example moves to the helper.
- **Left out:** a declarative handler that also binds and validates (it would fix the request pipeline and grow options until it became a framework); a router-wide bind-and-validate helper (useful for every handler, so its own change); options beyond `Body` and `Map`, such as a status code or extra headers (each its own change when a handler needs it); carrying the signer on the request context.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `httprouter`: adds paginating list handlers: the offset, simple and cursor helpers, response body options, the past-the-last skip, the wiring panics (unusable page sizes, missing signer), and errors returned unchanged.

## Impact

- **`http/httprouter`:** exported API grows by the new `pagination` package (`Pages`, `Offset`, `Simple`, `Cursor`, `Option`, `Body`, `Map`); the root `httprouter` package's API and behaviour are unchanged. The package's exposure shape is plain generic functions over a plain settings struct. It holds no state, so it has no fx Module, no Config and no runner. The module takes a minor bump: new exports, and a new requirement on `http/httppagination`.
- **`http/httppagination`:** README only (its "With fx" example uses the helper); its exported API doesn't change. Patch bump.
- **New dependencies:** in-repo only. httprouter requires `http/httppagination` v0.1.0, whose own requirements (`config/configvalue`, fx, and test-only `http/httpproblem` and go-playground/validator) httprouter already has.
- **Release:** one pull request touching both modules. httprouter requires httppagination's published v0.1.0, and httppagination's change is README-only, so neither waits on the other's release.
