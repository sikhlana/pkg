# Tasks

One pull request: every module the new one requires is already published. testing/httpclienttest is new, starting at 0.1.0. httpclient and httprestclient take patch bumps for README sections. No mocked interface changes, so there's no go generate step.

## 1. Spike and scaffolding

- [x] 1.1 Branch `add-httpclienttest` off `origin/main` after `git fetch` (`~/.ai/tools/branch_from_origin.py add-httpclienttest`), carrying this change's artifacts over. Done when `git log origin/main..` shows only the artifacts commit.
- [x] 1.2 Spike in `.scratch/` (about an hour), recording the answers in design.md under a Spike results heading:
  - does `fx.Decorate` inject `httpnegotiation.CodecGroup` into a decorator of `httpclient.Provider`, or is the `fx.Invoke` fallback needed (design Risks);
  - does a client request copied with `Host` kept from the request, falling back to `URL.Host` when empty, and served through an `http.ServeMux` reach a registered handler, with `PathValue` set, including a request whose `Host` overrides an IP URL's host, while a path the mux would redirect never reaches it (design Decision 2);
  - does an app's own decoration of `httpclient.Provider` stack with the fake's when either sits in a child module.

  Done when each question has an answer with the snippet that showed it. If an answer changes a decision, update design.md before going on.
- [x] 1.3 Create `testing/httpclienttest/` with:
  - a `go.mod` for `go.saifmahmud.name/pkg/testing/httpclienttest`, with the go directive from `.go-version`;
  - direct requirements on httpclient, httpnegotiation, fx and testify only; nothing from httprestclient, resty or any protobuf subpackage, not even for tests (design Goals);
  - a `VERSION` containing `0.1.0`;
  - a `Makefile` including `make/module.mk`;
  - `make gowork`, so `go.work` registers it.

  Done when `go build ./...` passes, `go.mod` has no replace directive, and `go.work` lists the module.

## 2. Matching, strays and records

- [x] 2.1 `httpclienttest.go`, `fake.go`, `errors.go`:
  - `New(t testing.TB, opts...)`, `WithCodecs` and `Fake`;
  - `Fake.Handle`, matching through an owned ServeMux by serving a copy of the request with `Host` kept from the request, falling back to `URL.Host` when empty (design Decision 2);
  - `Fake.Transport(next)`, an unexported pointer-receiver round tripper passing `CloseIdleConnections` on;
  - `AllowStray`;
  - `ErrNotFaked`.

  Strays fail through `assert.Fail` and return the wrapped sentinel (Decision 3). Test the scenarios of these requirements in specs/httpclienttest/spec.md:
  - "Requests are answered by the most specific matching pattern";
  - "Invalid or conflicting patterns fail the test";
  - "Stray requests fail the test", including the swallowed-error and redirect cases;
  - "Allowed strays reach the real transport", with an httptest server on 127.0.0.1 receiving a POST body unchanged;
  - matching on the wire host (a Host override, a port), HEAD answered by a GET pattern without a body, and a `Func` answer reading the body.

  Failures are observed through a stub embedding a real `testing.TB`, as httproutertest's tests do. Done when `go test -run 'Match|Pattern|Stray' -v ./...` shows them running and passing.
- [x] 2.2 `record.go`: `Record`, `Fake.Requests`, `Fake.Matched`, with bodies read in full before matching and kept, and every request passed on (matched copy, forwarded stray) given a fresh `Body`, `GetBody` and `ContentLength` (Decision 5). Test "Every request is recorded", including concurrent requests under `-race`, retries recorded once each, and an exhausted sequence's request listed under its pattern. Done when those tests run and pass.

## 3. Answers and codecs

- [x] 3.1 `answer.go`:
  - `Answer`, sealed by an unexported method;
  - `Status`, `Body`, `Response.WithHeader`;
  - `FailedConnection`, a `*net.OpError` around `ECONNREFUSED`;
  - `Delay`, ending with the request's context;
  - `Sequence`, exhausted counting as a stray;
  - `Func`, given the matched copy so path wildcards work (Decision 4).

  Test the scenarios of "Raw answers are sent as given", "Failed connections look real", "Delays end with the request's context" and "Sequences answer in turn". Done when they run and pass.
- [x] 3.2 `Value` through `httpnegotiation.Respond` with the fake's `Negotiator` on the request's context. `ErrNotAcceptable` fails the test naming the Accept header and the types on offer, and is returned to the caller. `Record.Decode` goes through `Negotiator.Bind` with the same failure contract as `httproutertest.Env.Decode` (Decisions 4 and 5).

  Test the scenarios of "Value answers are negotiated like a server's" and "Recorded bodies decode through the codecs", using httpnegotiation's JSON codec and a test codec claiming `application/x-test` for one type, declared in `helpers_test.go`. Done when they run and pass.

## 4. Wiring

- [x] 4.1 `module.go`: `Fake.Option()`, an `fx.Decorate` of `httpclient.Provider` that calls the real Provider, wraps the client's transport with the fake, and takes the codec group (or the spike's fallback) (Decision 1).

  Test the scenarios of "Under fx every named client sends through the fake" under `fxtest.New` with the real `httpclient.Module` and `ProvideClient`:
  - a middleware header reaching the record;
  - a resend-on-503 middleware producing two records;
  - an invalid config failing startup.

  Also test "Without fx a fake wraps a transport". Done when they run and pass.
- [x] 4.2 Check the dependency rule: `go list -deps -test ./...` lists no httprestclient, resty or `protobuf` package, and `go.mod` requires none of them.

## 5. Documentation

- [x] 5.1 Write `testing/httpclienttest/README.md` in the constitution's order:
  - the overview;
  - Configuration (none, say so);
  - Exported Members;
  - Usage, Standalone: `Transport(next)` with `WithCodecs`;
  - Usage, With fx: `Option()` beside the app's modules, and with httproutertest;
  - the limits from design Risks: one decoration of the Provider per scope; every Provider build is faked, httpbroadcast's publisher included, so such traffic needs a stub or `AllowStray`; `c.Transport` becomes the fake's own type; records carry no headers the instrumentation injects, such as `traceparent`;
  - matching on the wire host without its port, and HEAD answered by GET patterns.

  No backticks in table cells.
- [x] 5.2 Add a Test Helpers section to `http/httpclient/README.md` pointing at the module, and bump `http/httpclient/VERSION` by a patch.
- [x] 5.3 Add a "Testing REST clients" subsection under Usage, With fx in `http/httprestclient/README.md`, covering four points (design Decision 7):
  - millisecond retry waits in tests;
  - `Retry-After` on canned answers;
  - `FailedConnection` being retried;
  - `Delay` against the per-attempt timeout.

  Bump `http/httprestclient/VERSION` by a patch.
- [x] 5.4 Add a `testing/httpclienttest` row to the root `README.md` Modules table, in alphabetical order.

## 6. Verification

- [x] 6.1 Verify `testing/httpclienttest`: `make -C testing/httpclienttest fix`, then `lint`, `test` (with `-race`), then `vulncheck`. If `fix` changed files, the no-fix `lint` re-run is the source of truth.
- [x] 6.2 Verify `http/httpclient` and `http/httprestclient` with the same chain (README-only changes, so expect no code findings).
- [x] 6.3 Run `make sweep` from the root. If it fails, fix it and repeat 6.1 to 6.3 until it passes.

## 7. Review fixes (round 1)

- [x] 7.1 Fix the eight round-1 review findings recorded in design.md, Review fixes: `Body` without a content type, bare-host matching (with its spec scenario), httprestclient's README retry example, nil answers from `Func`, `Sequence` and `Delay`, `Handle` with a nil answer, `ErrSequenceExhausted` in errors.go, godoc doc links, and unprefixed returned errors. Each behavioural fix has a test, and 6.1 to 6.3 are re-run.

## 8. Review fixes (round 2)

- [x] 8.1 Fix the two round-2 review findings recorded in design.md, Review fixes: `Func(nil)` failing the test instead of hanging (and the nil-result message wording), and `Record.Decode` failing on an empty body before blaming the codecs, with spec, README and godoc in step. Each fix has a test, and 6.1 to 6.3 are re-run.

## 9. Review fixes (round 3)

- [x] 9.1 Fix the four round-3 review findings recorded in design.md, Review fixes: a matched request whose context has ended gets its error, a URL without an http or https scheme or a host is a stray, a pattern whose host has a port fails registration, and the matcher's assertion is unchecked again. Spec, godoc and README stay in step, each behavioural fix has a test, and 6.1 to 6.3 are re-run.

## 10. Review fixes (round 4, final nits)

- [x] 10.1 Fix the two final nits recorded in design.md, Review fixes: an empty method matched, recorded and reported as GET, and an empty body recorded as nil, with the godoc and README in step. Each has a test, and 6.1 to 6.3 are re-run.

## Workflow follow-up

- Run `/openspec-review-proposal` on this change before committing its artifacts.
- After implementation, archive on the same branch before opening the pull request, recording the spike results and any review fixes in design.md, and rolling Decisions 1, 3 and 7 into a `docs/http.md` section beside httproutertest's (design Rollup at archive).
