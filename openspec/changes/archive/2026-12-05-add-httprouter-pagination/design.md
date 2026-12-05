## Context

See proposal.md for why. `http/httppagination` (v0.1.0) gives a handler `OffsetQuery` and `CursorQuery` to embed and bind, `Resolve` to turn them into a `Page` or `CursorPage[K]` with the endpoint's default and cap, `NewPaginator`, `NewSimplePaginator` and `NewCursorPaginator` to build a page from rows, and `WriteHeaders` to send the `Link` and `Pagination-*` headers. It imports neither httprouter nor Echo, which was a deliberate choice in its own design. httprouter already sits on Echo v5 and httpnegotiation, whose `Respond` encodes a body by the request's Accept header and takes the body as `any`.

## Goals / Non-Goals

**Goals:**
- Cut a paginated handler to its bind, its validate, its queries and one helper call.
- Keep the handler in charge of its request: it binds, validates, checks whatever it needs, and calls the helper last.
- Serve proto list messages as well as JSON from the same helpers.

**Non-Goals:**
- Hiding binding and validation, in paginated handlers or elsewhere.
- Choosing a status code or adding headers beyond the pagination ones.
- Changing httppagination's API or behaviour.

## Decisions

### 1. One call per mode, the handler keeps its request

`Offset`, `Simple` and `Cursor` each take the Echo context, the endpoint's `Pages`, the query struct the handler bound, the handler's query functions and body options, and return an error for the handler to return. The handler binds and validates before calling. The query structs are taken by value, as the handler embedded them:

```go
func Offset[Row any](c *echo.Context, p Pages, q httppagination.OffsetQuery,
	count func(context.Context) (int, error),
	list func(context.Context, httppagination.Page) ([]Row, error),
	opts ...Option[Row]) error

func Simple[Row any](c *echo.Context, p Pages, q httppagination.OffsetQuery,
	list func(context.Context, httppagination.Page) ([]Row, error),
	opts ...Option[Row]) error

func Cursor[Row, K any](c *echo.Context, p Pages, q httppagination.CursorQuery,
	fetch func(context.Context, httppagination.CursorPage[K]) ([]Row, error),
	key func(Row) K,
	opts ...Option[Row]) error
```

```
 handler: Bind -> ValidateCtx -> (its own checks) -> pagination.Cursor(...)
                                                        |
   Resolve(Pages) --> fetch(ctx, page) --> NewCursorPaginator(rows, key)
        |                  |                         |
     error out          error out              body option --> WriteHeaders --> Respond(200)
```

Alternatives:
- A respond-only helper (write headers and respond). Rejected: it saves two lines and leaves resolving and building the paginator in every handler.
- A declarative handler that also binds and validates, returning an `echo.HandlerFunc`. Rejected: it owns the whole request, so a handler that needs a check between bind and query, another status or another header either drops back to hand-written code or grows the helper into options until it's a framework. It also needed a constraint and an accessor method added to httppagination for the helper to reach the embedded query. Bind and validate are boilerplate in every httprouter handler, not only paginated ones, so a router-wide helper for them is a separate change.

### 2. A subpackage of httprouter

`http/httprouter/pagination`, package `pagination`, imports httppagination, Echo and httpnegotiation. httprouter is the layer over Echo and httpnegotiation, so the integration sits there, as the constitution allows a layer over a sibling; httppagination stays HTTP-free. A subpackage keeps it out of the builds of apps that list no paginated endpoints. httprouter's module graph gains only httppagination: its requirements are already httprouter's.

Alternative: a subpackage of httppagination (`http/httppagination/router`). Rejected: it would make httppagination's module require Echo and httpnegotiation, the dependencies its own design kept out, while httprouter already has every requirement httppagination brings.

It holds no state and wires nothing, so it exports no Module, as utility packages don't.

### 3. `Pages` is a plain struct passed in

`Pages{Signer, DefaultSize, MaxSize}` is one endpoint's settings, built once in the handler's constructor from the injected `*httppagination.Signer`, and passed to every call. A struct, not a constructor: offset endpoints leave the signer unset, and a constructor would only move the checks below from the first request to construction, at the cost of a second way to build it.

Its invariants are checked by every helper before resolving anything, and a violation panics with a message starting with the package and helper (`pagination: Offset:`, `pagination: Cursor:`): `DefaultSize` below 1, `MaxSize` below `DefaultSize`, and, for `Cursor`, a nil `Signer`. httppagination's `Resolve` returns the default unchecked, so a `Pages{Signer: s}` that forgets the sizes would otherwise answer every request with an empty page whose headers disagree with its body, and fail every request that sends `per_page`. Each is a wiring mistake, not a request failure, and returning an error would render it like a failed query. The router's panic recovery still turns it into a 500 problem, and the first request, or the handler's first test, shows it.

Alternative: carry the signer on the request context, as httpnegotiation carries its negotiator. Rejected: the dependency becomes invisible in the handler's constructor, and a missing one surfaces only as a runtime failure on every request instead of a visible field.

### 4. The handler's query functions

- `Offset`: `count func(context.Context) (int, error)` and `list func(context.Context, httppagination.Page) ([]Row, error)`.
- `Simple`: `list`, the same function type as `Offset`'s, whose query must bind `page.FetchSize()` (one more than the page size) as its limit, not `page.Limit()`: the extra row is how the helper knows another page follows. The helper can't enforce that, since the handler's query decides how many rows come back; binding `Limit()` simply never shows a next page. The godoc and README say so.
- `Cursor`: `fetch func(context.Context, httppagination.CursorPage[K]) ([]Row, error)` and `key func(Row) K`, whose query binds `page.FetchSize()` for the same reason, and returns a backward page's rows in reverse sort order, as its reversed query reads them.

`Cursor` takes one fetch function, not three for first, after and before: the handler's switch on `page.Key()` and `page.Backward()` stays one readable function, and the helper doesn't have to guess which query runs when. The context passed is the request's.

`Offset` runs the count first and skips the list when the page's offset is at or past the count, as Laravel Go's `PaginateFunc` does: the response is the same empty page, without a query that can't return rows.

### 5. Variadic body options, page-level and item-level

A proto body's top level must be a message, so a proto endpoint answers with a list message built from the whole page (`&pb.ListOrdersResponse{Orders: ...}`), which a per-item mapper can't build. So the hook works on the page:

- `Option[Row]` carries a function from the page's rows to the body, as `any`.
- `Body[Row, B any](fn func([]Row) B) Option[Row]` builds the body from the page.
- `Map[Row, Resp any](fn func(Row) Resp) Option[Row]` builds a typed `[]Resp` by mapping the rows into `make([]Resp, len(rows))`, which is never nil, so JSON encodes the real type and an empty page encodes as `[]`, never `null`. It doesn't go through a paginator's `Map` method: the option only sees the rows, and building a throwaway paginator just to reach that method adds nothing.
- Without an option, the body is the rows. With several, the last applies: simpler than failing at request time for a mistake that's plain in the code.

Type inference holds at every call: `Row` comes from the query function, and `Body` and `Map` infer their own parameters from the function they're given, so no call spells out type arguments. Carrying the body as `any` loses nothing, since `httpnegotiation.Respond` takes `any`.

Alternatives: a required `toResp func(Row) Resp` (an identity function for handlers returning rows, and it can't build a proto list message); a variadic `...func(Row) Resp` (with no argument Go can't infer `Resp`, so every call without a mapper spells out the type arguments); a second set of helpers without the mapper (six functions instead of three).

Only `Body` and `Map` ship. Further options (a status code, extra headers) each need their own change, so the helpers don't drift into the declarative handler Decision 1 rejected.

### 6. Responding and errors

Each helper builds the paginator, applies the body option to its items, writes the headers to the response, and calls `httpnegotiation.Respond` with status 200. Every error, from resolving, the query functions or building the paginator, is returned unchanged and before any header is written. A failure inside `Respond` itself, such as a 406 when no codec can encode the body, is returned unchanged too, with the headers already set; httppagination's README accepts that, since a client reads no list from a problem.

## Risks / Trade-offs

- [A handler needs a step the helpers don't offer, such as another status] → It writes the steps itself with httppagination, as today; the helpers are a shortcut, not the only way.
- [Four body shapes are possible but only two options ship] → Rows, mapped rows and a page-built body cover JSON and proto; anything else is `Body` with a custom function.
- [The wiring panics (unusable page sizes, missing signer) reach clients as a 500] → They happen on the first request of a mis-wired endpoint, which its tests exercise.

## Migration Plan

Additive: no existing behaviour changes. httprouter goes from 0.9.0 to 0.10.0 (new exports, and a new requirement on the published `http/httppagination` v0.1.0). httppagination goes from 0.1.0 to 0.1.1 for its README. One pull request; merging publishes `http/httprouter/v0.10.0` and `http/httppagination/v0.1.1`.

At archive, consider rolling Decisions 1 and 5 (helpers over a declarative handler; page-level body options for proto) into `docs/pagination.md`.

## Review fixes

Round 1 of the implementation review (2026-12-05):

- `Map` maps the rows with a plain loop into `make([]Resp, len(rows))` instead of building a throwaway `httppagination.Paginator` to reach its `Map` method; Decision 5 now says so. The option only sees the rows, so the paginator existed only to reach a method.
- Tests follow the file they test: the protobuf `Body` test moved to `option_test.go`, and the binding tests and the page-size cap test, which drives both `Cursor` and `Offset`, moved to `pagination_test.go`.
- The `Offset` respond-failure test also checks that `Pagination-Page`, `Pagination-Total` and `Link` stay on the 406 problem, as the spec promises.
- httprouter's README defines `orderKeyOf`, which its proto `Body` example uses; httppagination's README defines `OrdersHandler` and its `pages` field for its "With fx" examples.
