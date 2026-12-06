# Tasks

Two pull requests in dependency order (design Migration Plan). httpproblem takes a minor bump for its new method; httprouter a patch for its README section. testing/httproutertest is new, starting at 0.1.0. No mocked interface changes, so there's no go generate step.

## 1. httpproblem: decode problems (first pull request)

- [ ] 1.1 Branch `add-httproutertest-problem` off `origin/main` after `git fetch` (`~/.ai/tools/branch_from_origin.py add-httproutertest-problem`), carrying this change's artifacts over. Done when `git log origin/main..` shows only the artifacts commit.
- [ ] 1.2 Add `Details.UnmarshalJSON` in `http/httpproblem/details.go` (design Decision 5): read a JSON object, fill the six defined members by name, decoding each into its type and failing on a wrong type, and put every other member in `Extensions` as `any`. Done when it builds and `go doc` shows it with godoc. A pointer receiver beside `MarshalJSON`'s value receiver is the constitution's decode-method exception.
- [ ] 1.3 Test the scenarios in specs/httpproblem/spec.md (round trip, missing members, wrong type), plus a body that isn't an object. The round trip goes through `MarshalJSON` and an httpproblem Writer's real output. Done when `go test -run Unmarshal -v ./...` shows them running and passing.
- [ ] 1.4 Add `Details.UnmarshalJSON` to `http/httpproblem/README.md`'s Exported Members. No backticks in table cells.
- [ ] 1.5 Bump `http/httpproblem/VERSION` from 0.2.0 to 0.3.0 (minor: a new method).
- [ ] 1.6 Verify `http/httpproblem`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`.
- [ ] 1.7 Run `go test -short ./...` across every module in `go.work`. If it fails, fix it and repeat 1.6 and 1.7.

## 2. testing/httproutertest (second pull request)

- [ ] 2.1 Wait for `http/httpproblem/v0.3.0` to be published (`GOPROXY=direct go list -m -versions go.saifmahmud.name/pkg/http/httpproblem` lists it), then branch `add-httproutertest-module` off `origin/main` after `git fetch`.
- [ ] 2.2 Create `testing/httproutertest/` with:
  - a `go.mod` for `go.saifmahmud.name/pkg/testing/httproutertest`, with the go directive from `.go-version`;
  - requirements on httpserver, httprouter, httpnegotiation, httpproblem v0.3.0, httpvalidation, fx and testify, and on nothing from httpopenapi or any protobuf subpackage, not even for tests (design Decision 2);
  - a `VERSION` containing `0.1.0`;
  - `use ./testing/httproutertest` in the root `go.work`.

  Done when `go build ./...` passes and `go.mod` has no replace directive.
- [ ] 2.3 `httproutertest.go` and `env.go`: `New(t testing.TB, name string, opts ...fx.Option)` and `Env`, with the app started and stopped through fxtest (Decision 1).
  - The handler and `Config` are captured by decorating `httpserver.Provider` and looked up by the populated `*httpserver.Server`.
  - The client IP resolver is built from the recorded config.
  - No module is added; the tests list `httpserver.Module`, `httprouter.Module` and the plug-ins themselves.

  Test the scenarios of "A named server is served as the app wires it" and "The app lives for the test":
  - production wiring with a server middleware header;
  - the app's validator rendering a 422;
  - the client IP through trusted proxies;
  - a port already in use not being bound;
  - stop hooks having run;
  - an unknown name;
  - a missing dependency.

  The test for an unknown name or a missing dependency runs the harness against a stub that embeds a real `testing.TB` and overrides `Errorf` and `FailNow`, recording the failure without ending the real test.
- [ ] 2.4 `handler.go`: `NewHandler(t, handler, opts...)` around a throwaway `httprouter.ProvideServer` (Decision 3). Test the "Single handler" scenario.
- [ ] 2.5 `request.go` and `options.go`: `Env.Do(t testing.TB, ...)` building its request with `t.Context()` (Decisions 4 and 6), with:
  - raw `string`, `[]byte` and `io.Reader` bodies sent unchanged;
  - other bodies encoded through the app's codec group, its chain walk re-derived as httprestclient's;
  - the client IP resolver on each request's context;
  - `WithHeader`, `WithCookie`, `WithAccept`, `WithContentType` and `WithRemoteAddr`.

  Test the scenarios of "Request bodies are encoded through the app's codecs" and "Requests can carry headers, cookies and negotiation choices". Use httpnegotiation's core codecs and a test codec claiming `application/x-test` for one type, declared in `helpers_test.go` (Decision 2).
- [ ] 2.6 `decode.go`: `Env.Decode`, `Env.Problem` and `Env.ValidationErrors` (Decisions 4 and 5). Test the scenarios of "Responses are decoded by their content type" and "Problems and validation entries can be read", with the test codec and the core codecs.
- [ ] 2.7 Check the dependency rule (Decision 2): `go list -deps -test ./...` lists no httpopenapi and no `protobuf` package, and `go.mod` requires neither.
- [ ] 2.8 Write `testing/httproutertest/README.md` in the constitution's order:
  - the overview;
  - Configuration (none, say so);
  - Exported Members;
  - Usage, Standalone (none: it's fx-built, say why);
  - Usage, With fx: `New` with a server module, the app's plug-ins, the server's Config and fakes; `NewHandler`; `Do`, `Decode`, `Problem`, `ValidationErrors`; and supplying a fake auth gate.

  No backticks in table cells.
- [ ] 2.9 Add a `## Test Helpers` section to `http/httprouter/README.md` pointing at `testing/httproutertest`, and bump `http/httprouter/VERSION` by a patch.
- [ ] 2.10 Add the `testing/httproutertest` row to the root `README.md` Modules table, in alphabetical order.
- [ ] 2.11 Verify `testing/httproutertest`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...` and `-race`, then `govulncheck ./...`.
- [ ] 2.12 Verify `http/httprouter` (README and VERSION changed): `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`.
- [ ] 2.13 Run `go test -short ./...` across every module in `go.work`. If it fails, fix it and repeat 2.11, 2.12 and 2.13.

## Workflow follow-up

- At archive, move design Decision 1 into `docs/http.md` under a testing heading, linked from httprouter's Test Helpers section, as design.md's "Docs rollup at archive" says.
- After the harness is published, a separate change can switch the create-go-project scaffold's handler test to it, and httpopenapi's tests can adopt it.
