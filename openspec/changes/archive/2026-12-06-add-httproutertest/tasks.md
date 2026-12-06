# Tasks

Two pull requests in dependency order (design Migration Plan). httpproblem takes a minor bump for its new method; httprouter a patch for its README section. testing/httproutertest is new, starting at 0.1.0. No mocked interface changes, so there's no go generate step.

## 1. httpproblem: decode problems (first pull request)

- [x] 1.1 Branch `add-httproutertest-problem` off `origin/main` after `git fetch` (`~/.ai/tools/branch_from_origin.py add-httproutertest-problem`), carrying this change's artifacts over. Done when `git log origin/main..` shows only the artifacts commit.
- [x] 1.2 Add `Details.UnmarshalJSON` in `http/httpproblem/details.go` (design Decision 5): read a JSON object, fill the six defined members by name, ignoring one of the wrong JSON type, and put every other member in `Extensions` as `any`; an absent or empty type is about:blank, a null body is a no-op, and well-formed JSON that isn't an object fails with a `*json.UnmarshalTypeError`. Done when it builds and `go doc` shows it with godoc. A pointer receiver beside `MarshalJSON`'s value receiver is the constitution's decode-method exception. Review rounds 1 to 4 shaped this; design.md Review fixes records why.
- [x] 1.3 Test the scenarios in specs/httpproblem/spec.md (round trip, missing members, wrong type), plus a body that isn't an object. The round trip goes through `MarshalJSON` and an httpproblem Writer's real output. Done when `go test -run Unmarshal -v ./...` shows them running and passing.
- [x] 1.4 Add `Details.UnmarshalJSON` to `http/httpproblem/README.md`'s Exported Members. No backticks in table cells.
- [x] 1.5 Bump `http/httpproblem/VERSION` from 0.2.0 to 0.3.0 (minor: a new method).
- [x] 1.6 Verify `http/httpproblem`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`.
- [x] 1.7 Run `go test -short ./...` across every module in `go.work`. If it fails, fix it and repeat 1.6 and 1.7.
- [x] 1.8 Review round 1 fixes (design.md Review fixes): a null body is a no-op, not a failure, with the spec's failure clause and a Null error field scenario updated to match; the godoc and README row say a null defined member counts as absent, any object decodes so a caller checks Status, and embedding Details takes over a struct's JSON. Tests for a null body, a null non-pointer field, a null defined member and an object without problem members. Done when the 1.6 gates and the 1.7 sweep pass again.
- [x] 1.9 Review round 2 fixes (design.md Review fixes): a wrong-typed defined member is ignored, not a failure; an absent, null or ignored type decodes as about:blank; a body that isn't an object or null fails with a *json.UnmarshalTypeError naming Details. Spec requirement split in three to fit the length limit, with the Wrong type scenario flipped and Not an object and Absent type scenarios added. Godoc, README row and tests updated. Done when the 1.6 gates and the 1.7 sweep pass again.
- [x] 1.10 Review round 3 fixes (design.md Review fixes): status takes any integral JSON number that fits an int (409.0, 4.09e2), and an explicit empty type decodes as about:blank, each with a test and a spec scenario; the godoc and README narrow the UnmarshalTypeError claim to well-formed JSON and say a wrong-typed member is dropped; design Decision 5 and task 1.2 match the code. Done when the 1.6 gates and the 1.7 sweep pass again.

## 2. testing/httproutertest (second pull request)

- [x] 2.1 Wait for `http/httpproblem/v0.3.0` to be published (`GOPROXY=direct go list -m -versions go.saifmahmud.name/pkg/http/httpproblem` lists it), then branch `add-httproutertest-module` off `origin/main` after `git fetch`.
- [x] 2.2 Create `testing/httproutertest/` with:
  - a `go.mod` for `go.saifmahmud.name/pkg/testing/httproutertest`, with the go directive from `.go-version`;
  - requirements on httpserver, httprouter, httpnegotiation, httpproblem v0.3.0, httpvalidation, fx and testify, and on nothing from httpopenapi or any protobuf subpackage, not even for tests (design Decision 2);
  - a `VERSION` containing `0.1.0`;
  - `use ./testing/httproutertest` in the root `go.work`.

  Done when `go build ./...` passes and `go.mod` has no replace directive.
- [x] 2.3 `httproutertest.go` and `env.go`: `New(t testing.TB, name string, opts ...fx.Option)` and `Env`, with the app started and stopped through fxtest (Decision 1).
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
- [x] 2.4 `handler.go`: `NewHandler(t, handler, opts...)` around a throwaway `httprouter.ProvideServer` (Decision 3). Test the "Single handler" scenario.
- [x] 2.5 `request.go` and `options.go`: `Env.Do(t testing.TB, ...)` building its request on the calling test's context values without its cancellation (`context.WithoutCancel(t.Context())`, Decisions 4 and 6), with:
  - raw `string`, `[]byte` and `io.Reader` bodies sent unchanged;
  - other bodies encoded through the app's codec group, its chain walk re-derived as httprestclient's;
  - the client IP resolver on each request's context;
  - `WithHeader`, `WithCookie`, `WithAccept`, `WithContentType` and `WithRemoteAddr`.

  Test the scenarios of "Request bodies are encoded through the app's codecs" and "Requests can carry headers, cookies and negotiation choices". Use httpnegotiation's core codecs and a test codec claiming `application/x-test` for one type, declared in `helpers_test.go` (Decision 2).
- [x] 2.6 `decode.go`: `Env.Decode`, `Env.Problem` and `Env.ValidationErrors` (Decisions 4 and 5). Test the scenarios of "Responses are decoded by their content type" and "Problems and validation entries can be read", with the test codec and the core codecs.
- [x] 2.7 Check the dependency rule (Decision 2): `go list -deps -test ./...` lists no httpopenapi and no `protobuf` package, and `go.mod` requires neither.
- [x] 2.8 Write `testing/httproutertest/README.md` in the constitution's order:
  - the overview;
  - Configuration (none, say so);
  - Exported Members;
  - Usage, Standalone (none: it's fx-built, say why);
  - Usage, With fx: `New` with a server module, the app's plug-ins, the server's Config and fakes; `NewHandler`; `Do`, `Decode`, `Problem`, `ValidationErrors`; and supplying a fake auth gate.

  No backticks in table cells.
- [x] 2.9 Add a `## Test Helpers` section to `http/httprouter/README.md` pointing at `testing/httproutertest`, and bump `http/httprouter/VERSION` by a patch.
- [x] 2.10 Add the `testing/httproutertest` row to the root `README.md` Modules table, in alphabetical order.
- [x] 2.11 Verify `testing/httproutertest`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...` and `-race`, then `govulncheck ./...`.
- [x] 2.12 Verify `http/httprouter` (README and VERSION changed): `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`.
- [x] 2.13 Run `go test -short ./...` across every module in `go.work`. If it fails, fix it and repeat 2.11, 2.12 and 2.13.
- [x] 2.14 Review round 1 fixes on the httproutertest pull request (design.md Review fixes): fail for a server not built through httpserver.Provider, WithHeader sets the Host, TLS-enabled servers get a completed TLS connection state, ValidationErrors fails without an errors member, a missing response content type is named, the duplicate-name wording, options' tests in options_test.go, and the encoded-body note; plus the four accepted deviations recorded. Done when 2.11 to 2.13 pass again.
- [x] 2.15 Review round 2 fixes on the httproutertest pull request (design.md Review fixes and Decision 1): the test's options in an fx.Module beneath the harness's Provider decoration so an app's root decoration stacks on it, TLS state decided only by the server's Config and set after the options, a null errors member failing ValidationErrors, and the io.Reader length wording. Done when 2.11 to 2.13 pass again.
- [x] 2.16 Review round 3 fixes on the httproutertest pull request (design.md Review fixes and Decision 1): read the server and codec group inside the harness's module, document the top-level-only fx options, send requests without t's cancellation so cleanups can use Do, and give the TLS server name no port and no IP. Done when 2.11 to 2.13 pass again.

## Workflow follow-up

- At archive, move design Decision 1 into `docs/http.md` under a testing heading, linked from httprouter's Test Helpers section, as design.md's "Docs rollup at archive" says.
- After the harness is published, a separate change can switch the create-go-project scaffold's handler test to it, and httpopenapi's tests can adopt it.
