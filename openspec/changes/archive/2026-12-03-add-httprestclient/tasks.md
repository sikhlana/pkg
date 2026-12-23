# Tasks

## 1. Scaffold

The module is new, so it starts at 0.1.0 with no bump task. httpclient isn't changed, so it gets no bump either. No mocked interface is involved, so there's no go generate task. Nothing is copied from the earlier library's `http/client`.

- [x] 1.1 Run `git fetch`, then branch `add-httprestclient` off `origin/main` (`~/.ai/tools/branch_from_origin.py add-httprestclient`). Done when `git log -1` shows `origin/main`'s head.
- [x] 1.2 Create `http/httprestclient/` with:
  - a `go.mod` for `github.com/sikhlana/pkg/http/httprestclient`, with the go directive from `.go-version`;
  - a `VERSION` containing `0.1.0`;
  - a `README.md` with the constitution's sections, filled in by later groups as their exports land;
  - the files laid out per the constitution: `httprestclient.go` (package doc), `config.go`, `provider.go`, `client.go`, `errors.go`, `module.go`.

  Register `./http/httprestclient` in the root `go.work` and add its row to the root README's Modules table, alphabetically. Require `resty.dev/v3` at `v3.0.0-rc.4`, the published `http/httpclient` v0.1.0 and `config/configvalidator` v0.2.0, fx and testify at the versions httpclient uses. Done when `go build ./...` passes in the module.

## 2. Config

- [x] 2.1 `config.go`, per design Decision 2: `Config` embedding `httpclient.Config` with `mapstructure:",squash"`, plus `base_url` (`required,url`), `retry_count` (`gte=0`), `retry_wait_time` (`gte=0`), `retry_max_wait_time` (`omitempty,gte=0,gtefield=RetryWaitTime`) and `retry_allow_non_idempotent`; `DefaultRetryWaitTime` (100ms) and `DefaultRetryMaxWaitTime` (2s) with unexported resolvers, the maximum's returning `max(DefaultRetryMaxWaitTime, the resolved wait)` when zero. No `Validate`. Done when the package builds.
- [x] 2.2 Tests in `config_test.go` for the spec's "Config validation" scenarios: no `base_url`, a relative one, a maximum below the wait, a zero maximum beside a 3s wait passing, the maximum's resolver returning 2s for a zero or 100ms wait and 3s for a 3s wait (an internal test through `export_test.go`), every problem at once (comparing the joined keys exactly: `base_url`, `retry_count`, `timeout`, `tls`), and one block loaded through configloader setting `base_url`, `retry_count` and `timeout` side by side. Done when `go test -run 'TestConfig' -v ./...` passes.
- [x] 2.3 Add the Configuration table (pointing at httpclient's README for the embedded keys, and saying that a zero `retry_max_wait_time` means 2s or the wait, whichever is larger) and the Config, DefaultRetryWaitTime and DefaultRetryMaxWaitTime rows to the module README. Done when every Config field and export from this group has a row.

## 3. Provider

- [x] 3.1 `provider.go`, per design Decisions 3 to 6: `Provider`, `NewProvider` (no parameters) and a discarding resty logger. The Provider validates the Config through `configvalidator.Validate`, returns `ErrNilClient` for a nil `*http.Client` (or a nil pointer behind it), builds `resty.NewWithClient(hc)`, sets the base URL and the logger, and when `retry_count` is above zero sets the count, the resolved waits and `SetRetryAllowNonIdempotent`, and adds `resty.RetryConditionStatusTooManyRequests` and `resty.RetryConditionStatus5XX`. It calls no resty setter that changes the `*http.Client`. `ErrNilClient` goes in `errors.go`. Done when the package builds.
- [x] 3.2 Tests in `provider_test.go`, with clients built through httpclient's Provider against `httptest` servers on 127.0.0.1:0, one per spec scenario of:
  - "Relative URLs join the base URL": `users/7` and `/users/7?expand=1` under `/v1`, and an absolute URL passing through;
  - "Retry is off unless configured": one request for a 503, and for "A wait above the default maximum" a client built with a 3s wait and no maximum reporting 3s from both `RetryWaitTime()` and `RetryMaxWaitTime()`, without sleeping;
  - "What a retry retries": a transient 503, retries running out on 500 (three requests), a 404 and a 501 each sent once;
  - "Retry-After is honoured": a 429 with `Retry-After: 1` waiting about a second past a 100ms maximum, and a 503 with `Retry-After: 3600` ended by a 200ms context deadline;
  - "Non-idempotent methods retry only when allowed": a POST sent once, then twice with the switch on;
  - "The overall timeout bounds each attempt": a slow first attempt cut at about 100ms and retried, and a 300ms context deadline ending five retries against a 503;
  - "resty logs nothing": a retried and failed request with `os.Stderr` redirected to a pipe in a non-parallel test, the pipe empty;
  - the wrapped `*http.Client` unchanged after the build (same pointer, same `Timeout` and `Transport`), and `ErrNilClient` for a nil client.

  Done when `go test -run 'TestProvider' -v ./...` passes.
- [x] 3.3 Add the Provider, NewProvider and ErrNilClient rows to the module README, and its Standalone usage (httpclient's Provider, then this one), with the timeout-per-attempt worst case, the uncapped `Retry-After` note and the advice to put a deadline on contexts of requests that retry. Done when every export from this group has a row and the Standalone example compiles as an `Example` test.

## 4. Named clients under fx

- [x] 4.1 `client.go` and `module.go`, per design Decision 1: `NameTag(name)`; `ProvideClient(name, config, anns...)`, which checks the name (`ErrInvalidName`, in `errors.go`), provides the config privately, registers `httpclient.ProvideClient(name, ...)` from the embedded Config, and provides the REST client under `NameTag(name)` built through the Provider from the Config and the client tagged `httpclient.NameTag(name)`, wrapping every failure with the client's name; `Module` (`fx.Module("httprestclient", fx.Provide(NewProvider))`). Done when the package builds.
- [x] 4.2 Tests in `client_test.go` and `module_test.go`, running the real `httpclient.Module` and `Module` under `fxtest.New`, for the spec's "A REST client sits on an httpclient client of the same name", "RoundTripper middleware runs on every attempt", "Names are checked at startup" and "A decoration of the Provider applies to every REST client" scenarios: both layers injected, the REST client sending through the injected httpclient client; not built when neither layer is injected; a build failure naming the client and matching `fs.ErrNotExist`; httpclient middleware counting three attempts; `billing:v2` failing with `ErrInvalidName`; a name provided twice; a root decoration counting two builds with their own Configs; `fx.ParamTags` reaching a config constructor. Done when `go test -run 'TestProvideClient|TestModule' -v ./...` passes.
- [x] 4.3 Add the Module, ProvideClient, NameTag and ErrInvalidName rows to the module README, its With fx usage, and an "Adding resty middleware" section showing the `fx.Decorate` on `NameTag(name)` and why not per consumer (design Decision 7). Done when every export has a row, the README's tables pass the constitution's table rules, and the decorate example compiles as an `Example` test.

## 5. Verification

- [x] 5.1 In `http/httprestclient`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`. Done when every step passes with no new warnings.
- [x] 5.2 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 5.1 and 5.2 until it passes. Done when every module passes.

## 6. Review fixes

- [x] 6.1 Resolve a zero `retry_wait_time` beside a set maximum to `min(DefaultRetryWaitTime, retry_max_wait_time)`; test the resolvers and a built client with a 50ms maximum reporting 50ms for both. Update the spec's "Retry is off unless configured", Decision 2 and the README.
- [x] 6.2 Change `base_url` to `required,http_url,excludesall=?#`; test `localhost:8080`, `billing.internal:8080`, `ftp://x`, a query and a fragment failing under `base_url`. Update the spec's "Config validation", Decision 2 and the README.
- [x] 6.3 Validate the whole Config in the adapter `ProvideClient` hands to `httpclient.ProvideClient`; test a supplied Config with `timeout` `-1s` and no `base_url` failing startup naming `billing`, `timeout` and `base_url`, with either layer injected. Update Decision 1 and the spec.
- [x] 6.4 Retry refused and reset connections, gated by idempotency; test a refused attempt, a refused POST, and a reset connection, each with a `retry_count` 0 control showing the error. Add both to the spec's "What a retry retries" with a scenario each, and a line in Decision 4.
- [x] 6.5 Check whether a timeout reading the body retries; it doesn't, so keep the repro as a test showing one attempt and narrow the spec, the README and Decision 5 to "a timeout before the response headers arrive".
- [x] 6.6 Say in the README's "Adding resty middleware" and Decision 7 that the decoration goes at the app's root, since fx scopes it to the declaring module's subtree.
- [x] 6.7 Record in Decision 3 why `ProvideClient` passes no name option to the Provider.
- [x] 6.8 Re-run 5.1 and 5.2.

## Workflow follow-up

- Before opening the PR, with every task ticked: trial-archive, archive on the same branch, record what actually happened in the archived design.md, and roll Decisions 1, 2 and 4 into an httprestclient section of `docs/http.md`.
