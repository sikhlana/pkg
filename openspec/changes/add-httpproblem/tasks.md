# Tasks

Two tiers (design Migration Plan). Groups 1 to 5 are pull request 1, `http/httpproblem` alone. Groups 6 and 7 are pull request 2 and wait for `http/httpproblem/v0.1.0` to publish. httpproblem is new, so it starts at 0.1.0 with no bump task. No mocked interface is involved, so there's no go generate task. The branch `add-httpproblem` already exists, taken from `origin/main` at e25877c.

## 1. Scaffold httpproblem

- [x] 1.1 Create `http/httpproblem/` with:
  - a `go.mod` for `github.com/sikhlana/pkg/http/httpproblem`, with the go directive from `.go-version`, requiring fx and testify at the versions httprouter uses;
  - a `VERSION` containing `0.1.0`;
  - a `README.md` with the constitution's sections, filled in by later groups as their exports land (Configuration says it has none, as httpnegotiation's does);
  - the package laid out per the constitution: `httpproblem.go` (package doc), `interfaces.go`, `details.go`, `from.go`, `writer.go`, `extractor.go`.

  Register `./http/httpproblem` in the root `go.work` and add its row to the root README's Modules table, alphabetically. Done when `go build ./...` passes in the module.

## 2. Problems from errors

- [x] 2.1 `interfaces.go`, `details.go` and `from.go`, per design Decisions 3, 4 and 8:
  - the opt-in interfaces, with status as `StatusCode() int` and the type as a full URI reference;
  - `Details` with its extension members and the ordered `MarshalJSON` (defined members in order, then extensions sorted by name, reserved names dropped), and `ContentType`;
  - `From`, building a problem from an error and a request: each interface found with `errors.AsType`, the outermost match winning, status defaulting to 500, title to the status text, type to `about:blank`, code to the `Coder` value or the snake_case status text (none for a status without text), and instance to the request's escaped path (`r.URL.EscapedPath()`).

  Done when the package builds.
- [x] 2.2 Tests in `details_test.go` and `from_test.go` for the spec's "Errors render as problem details" (including "The outer status wins"), "Only text an error opts in to reaches the client", "The type is the error's own", "The code names the problem for clients", "The instance defaults to the request's escaped path" (including `/files/My%20Doc`) and "Members come in a fixed order" scenarios, plus the error's own extension members and a reserved name dropped from "Extension members beside the defined ones". Done when `go test -run 'TestDetails|TestFrom' -v ./...` passes.
- [x] 2.3 Add the interface, Details, ContentType and From rows to the README. Done when every export from this group has a row.

## 3. The writer and extractors

- [x] 3.1 `writer.go` and `extractor.go`, per design Decisions 6 and 8:
  - `Extractor` (a function of the request's context returning members), `ExtractorGroup`, the tag constant `group:"httpproblem:extractor"`, and `ProvideExtractor(constructor)`, tagging the constructor's result into the group with `fx.ResultTags` alone (no `fx.As`, since `Extractor` is a func type); its godoc says the constructor must return `httpproblem.Extractor`;
  - a writer built from extractors, leaving out a nil one, whose zero value has none;
  - writing an error: `From`, then the extractors' members, then the error's own again so they win, then encoding before anything is written, retrying without extension members when encoding fails, then removing `Content-Encoding`, `Content-Length` and `Content-Disposition`, then writing `application/problem+json`, the status and the body.

  Done when the package builds.
- [x] 3.2 Tests in `writer_test.go` and `extractor_test.go`, through `httptest.NewRecorder`, for the spec's "Extension members beside the defined ones" (an extractor's members, the error winning on a shared name), "A problem that can't be encoded is still answered" (an extension holding a channel), "Headers describing the replaced body are cleared", "Problems render outside a router" (a net/http middleware writing a 401) and "Extractors plug in once for the whole app" ("Nothing to add", and a nil extractor left out) scenarios, plus `ProvideExtractor` under `fxtest.New` delivering its extractor to an `fx.In` struct with a `[]httpproblem.Extractor` field tagged `group:"httpproblem:extractor"`. Done when `go test -run 'TestWriter|TestExtractor|TestProvideExtractor' -v ./...` passes.
- [x] 3.3 Add the writer, Extractor, ExtractorGroup and ProvideExtractor rows to the README, the ProvideExtractor row saying its constructor must return httpproblem.Extractor. Write its Standalone usage (a net/http auth middleware writing a problem) and its With fx usage (an extractor provided once beside httprouter). Done when every export has a row, the Standalone example compiles as an `Example` test, and the README's tables pass the constitution's table rules.

## 4. Docs

- [x] 4.1 Add the "httpproblem: one problem shape inside and outside the router" section to `docs/http.md` from design Decisions 1 to 5, including why problem rendering lives in httprouter rather than a plug, and link it from the page's opening paragraph. Done when the section exists and the page's links resolve.

## 5. Verify httpproblem

- [x] 5.1 In `http/httpproblem`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`. Done when every step passes with no new warnings.
- [x] 5.2 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 5.1 and 5.2 until it passes. Done when every module passes.
- [x] 5.3 Review fixes (code review at 2e33fcf, design Review fixes): a zero status renders as 500 (spec scenario "A zero status", tests in `from_test.go` and `writer_test.go`, StatusCoder godoc and README row); README rows for the interface methods and Details fields; one list of defined member names in `details.go`, `definedCount` dropped; the archive link follow-up below. Done when 5.1 and 5.2 pass again and `openspec validate add-httpproblem --strict` passes.

## 6. httprouter

Waits for `http/httpproblem/v0.1.0` to publish (design Migration Plan).

- [ ] 6.1 Bump `http/httprouter/VERSION` from 0.4.0 to 0.5.0 (minor: a new export, a new requirement and the response body change), and require the published `http/httpproblem` v0.1.0. Done when `go build ./...` passes in the module.
- [ ] 6.2 `problem.go`, per design Decisions 2 and 5:
  - an `Extractors []httpproblem.Extractor` field on `ProviderParams` tagged `group:"httpproblem:extractor"`, and the Provider building a writer from them for each router;
  - the error handler: nothing for a committed response; `*echo.ProblemError` and `ProblemErrorer` rendered with their members and code from their status, a nil problem as a 500; `*echo.HTTPError` through an adapter carrying its status, its message as the detail when non-empty, and unwrapping to the error it wraps; any other error passed to the writer as it is;
  - one status resolution used by the handler and by `report.responseStatus`, replacing `problemOf`;
  - `echo.ProblemDetailsHTTPErrorHandler` removed from the router's config.

  Done when the package builds.
- [ ] 6.3 Tests in `problem_test.go`, end to end through `ProvideServer`, for the spec's modified "Errors render as problem details" ("Code and instance", "An error shaping its own problem"), "Echo's errors render as before" and "Routers without fx take extractors" scenarios, and an extractor reaching two servers under `fxtest.New`. Re-run the existing error, CSRF, body limit, timeout, panic and span status tests unchanged. Done when `go test -run 'TestProblem|TestError|TestReport|TestStandalone' -v ./...` passes, and the full `go test ./...` passes.
- [ ] 6.4 Update the httprouter README: the ProviderParams.Extractors row, the error-rendering paragraph in Usage (httpproblem, the `code` and `instance` members, how Echo's errors render), and a note that response bodies gain `code` and `instance` from 0.5.0. Done when every new export has a row and the README's tables pass the constitution's table rules.

## 7. Verify httprouter

- [ ] 7.1 In `http/httprouter`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`. Done when every step passes with no new warnings.
- [ ] 7.2 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 7.1 and 7.2 until it passes. Done when every module passes.

## Workflow follow-up

- When archiving, re-point the `docs/http.md` link to `openspec/changes/add-httpproblem/design.md` at `openspec/changes/archive/<date>-add-httpproblem/design.md`, as the httpnegotiation section links its archive.
- Archive the change on pull request 2's branch once every task is ticked, recording deviations and review fixes in design.md, so code, synced specs and archive merge together.
- Start `add-httpvalidation` from `origin/main` after pull request 2 merges.
