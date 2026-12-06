## 1. Package scaffold

- [x] 1.1 Create `http/httprouter/pagination` with `pagination.go` holding the package doc, and add `http/httppagination` v0.1.0 to `http/httprouter/go.mod`; verify `go build ./...` passes from `http/httprouter` and `go mod tidy` adds no other new module

## 2. Settings and body options

- [x] 2.1 Add `Pages` (`Signer`, `DefaultSize`, `MaxSize`) in `pages.go`, with an unexported check each helper runs first that panics, naming the helper, for `DefaultSize` below 1 or `MaxSize` below `DefaultSize`; verify godoc says offset endpoints leave `Signer` unset, and `pages_test.go` covers both panics' messages
- [x] 2.2 Add `Option[Row]`, `Body` and `Map` in `option.go`, `Map` mapping through the paginator's `Map` method, with the rows as the body when no option is given and the last option applying when several are; verify `option_test.go` covers no option, `Body`, `Map` keeping order and type, `Map` on an empty page encoding as `[]`, and `Map` then `Body`

## 3. Helpers

- [x] 3.1 Add `Offset` in `offset.go`: resolve, count, skip the list when the offset is at or past the count, list, build the paginator, apply the body option, write the headers, respond 200 through `httpnegotiation.Respond`; verify tests through a real httprouter router for the spec's middle page, defaults applied, page past the last (list not called), nothing matches (list not called), a list error returned with no pagination headers and a 500 problem, unset sizes panicking with `pagination: Offset:` before the count runs, and a `Respond` failure (an Accept no codec matches) returned as a 406 problem
- [x] 3.2 Add `Simple` in `simple.go` with the same flow and no count, its godoc saying the list binds `page.FetchSize()`; verify the extra-row and exactly-a-page scenarios through a real router
- [x] 3.3 Add `Cursor` in `cursor.go`, its godoc saying the fetch binds `page.FetchSize()` and returns a backward page in reverse sort order: panic with `pagination: Cursor: ...` on a nil signer or unusable sizes before resolving, then resolve with the signer, fetch, build the cursor paginator with the key function, apply the body option, write the headers, respond 200; verify tests through a real router for the first page, following the `next` link (the fetch receives the cursor page past the first page's last row), following the `prev` link (a backward page whose reversed rows come back in forward order), a default of 50 above a cap of 20 panicking, the nil-signer panic and its 500 through the router, a tampered cursor rendering 400 `invalid_cursor` with the fetch not called, and a page size above the cap rendering 422 `validation_failed` with no query function called
- [x] 3.4 Add a test that binds a request struct embedding `httppagination.OffsetQuery`, and one embedding `httppagination.CursorQuery`, through a real router's `c.Bind`, checking absent `page` and `per_page` stay nil, sent values fill the pointers, and `per_page=0` fails `c.ValidateCtx` with `validation_failed`; verify both pass
- [x] 3.5 Add a test where `Body` builds a `structpb.ListValue` from the page and the request negotiates protobuf, checking the response decodes as that message; verify it passes

The router-backed tests in 3.1 to 3.5 build their router through httprouter's exported no-fx `NewProvider`, with httpnegotiation's codecs (and its protobuf codec for 3.5) and httpvalidation's struct validator, since httprouter's own test helpers are unexported.

## 4. Docs and versions

- [x] 4.1 Add the pagination helpers to `http/httprouter/README.md`, splitting Exported Members into `### httprouter` and `### httprouter/pagination` subsections as telemetry's README does, with the new package's rows (`Pages`, `Offset`, `Simple`, `Cursor`, `Option`, `Body`, `Map`), and a Usage subsection with a cursor handler, an offset handler, a proto `Body`, and the rule that `Simple` and `Cursor` queries bind `FetchSize()`; verify every new export appears and the tables follow the repo's Markdown rules
- [x] 4.2 Change `http/httppagination/README.md`'s "With fx" example to use the helpers, keeping the hand-written flow as the way to go beyond them; verify the example matches the helpers' signatures
- [x] 4.3 Bump `http/httprouter/VERSION` from 0.9.0 to 0.10.0 (minor: new exports and a new requirement); verify the file holds `0.10.0`
- [x] 4.4 Bump `http/httppagination/VERSION` from 0.1.0 to 0.1.1 (patch: README only); verify the file holds `0.1.1`

## 5. Verification

- [x] 5.1 From `http/httprouter`, run `modernize -fix ./...`, `golangci-lint run --fix ./...` (re-run without `--fix` if it changed files), the full `go test ./...` and `govulncheck ./...`; verify every step passes with no new warnings
- [x] 5.2 From `http/httppagination`, run the same chain; verify every step passes
- [x] 5.3 Run `go test -short ./...` across every module in `go.work`; if it fails, fix and repeat 5.1, 5.2 and this step until all pass
