# Design

## Context

See proposal.md for why. httprestclient copies httprouter's relationship to httpserver ([docs/http.md](../../../docs/http.md), "httprouter is a layer over httpserver"): an embedded, squashed Config, and a `Provide*` helper that registers the instance through the base module's own helper. The base it sits on, httpclient, already owns the transport, TLS, proxy, timeouts and the ordered RoundTripper chain ([docs/http.md](../../../docs/http.md), "httpclient: outbound clients"). resty's behaviour below is read from `resty.dev/v3@v3.0.0-rc.4`.

## Goals / Non-Goals

**Goals:**

- A REST client an operator configures in one block with its transport, and that adds nothing to httpclient's per-attempt path beyond what resty does.
- Retry that means what an operator expects from "retry_count: 3": transient failures and overloaded or failing backends, not timeouts alone.

**Non-Goals:**

- resty request and response middleware as ordered fx groups: parked, together with first-class Echo middleware for httprouter, as one later change. RoundTripper middleware through httpclient covers auth, tracing and signing; the README says how to add resty middleware once (Decision 7).
- Request logging: it comes to httpclient later, as middleware, so both layers get it.
- An OnStop calling resty's `Client.Close`: it only runs close hooks and stops the load balancer and certificate watcher, none of which this module turns on.
- resty's load balancer, circuit breaker, certificate watcher, debug mode and custom retry strategies. Each is reachable through resty's API on the injected client if an app needs it.

## Decisions

### 1. A layer over httpclient, registered through httpclient.ProvideClient

`ProvideClient(name, config, anns...)` provides the constructor's Config privately under `name:"httprestclient:config::provided:<name>"`, registers `httpclient.ProvideClient(name, ...)` with an adapter that validates the whole Config and returns its embedded `httpclient.Config`, and provides the REST client under `NameTag(name)` (`name:"httprestclient:client:<name>"`), built through the app's Provider from the Config and the injected `*http.Client` tagged `httpclient.NameTag(name)`. The client is httpclient's in every respect but its wrapper: RoundTripper middleware comes through `httpclient.ProvideMiddleware(name, ...)`, its records carry `client=<name>`, and httpclient's checks for duplicate names apply.

The constitution's exception for a module that is a layer over a sibling (httprouter over httpserver) covers the import. The alternative, a REST constructor that takes an already-declared httpclient client, puts one client in two declarations with its name in three places, as docs/http.md says of httprouter.

Unlike httprouter's `ProvideServer`, this helper takes `anns ...fx.Annotation`, applied to the config constructor after its own: it has no variadic of constructors, so the constitution's rule for helpers that build named instances applies. httpclient's unknown-name check has nothing to check here, since this module adds no per-name groups; an invalid name fails with httprestclient's own `ErrInvalidName` before httpclient sees it.

The adapter validates the whole Config, not just the embedded part, because httpclient's client is built first and its Provider checks only the embedded keys. Without it, a Config that didn't come through configloader (an `fx.Supply`, a hand-built constructor) reported its transport problems on one start and `base_url` or `retry_count` on the next. With it, every problem fails together, under the client's name, whichever layer is injected. The Provider validates again when it builds the REST client; validating twice is a one-shot cost at startup.

### 2. The Config embeds httpclient's and has no Validate

`Config` embeds `httpclient.Config` with `mapstructure:",squash"` and adds `base_url` (`required,http_url,excludesall=?#`), `retry_count` (`gte=0`), `retry_wait_time` (`gte=0`), `retry_max_wait_time` (`omitempty,gte=0,gtefield=RetryWaitTime`) and `retry_allow_non_idempotent`. `DefaultRetryWaitTime` (100ms) and `DefaultRetryMaxWaitTime` (2s) come with unexported resolvers, as the earlier library had them.

`base_url` takes `http_url` rather than `url`: validator's `url` accepts `localhost:8080` and `billing.internal:8080` (a scheme with an opaque part) and `ftp://x`, each of which passes startup and then fails every request with "unsupported protocol scheme". `http_url` requires an http or https scheme and a host. `excludesall=?#` refuses a query or a fragment, since resty appends the request's path to the raw base URL, which would put the path inside the query. validator v10 has no tag for "no query"; `excludesall` over the two characters is the plainest equivalent, and neither can appear unescaped anywhere else in a URL.

It has no `Validate`, deliberately: configvalidator calls only the outermost Validator in a branch and skips one when a tag beneath it fails. A `Validate` here would hide tlsconfig's beneath the embedded Config, and be hidden itself by any failing tag (httpclient's design, Decision 7, and docs/http.md, "Every config problem at once"). With tags alone, every problem in the block is reported in one pass. Roll the "a layer stays tag-only" point into docs/http.md at archive.

`omitempty` on the maximum lets it stay zero beside a non-zero wait. A zero maximum resolves to `DefaultRetryMaxWaitTime` or the resolved wait, whichever is larger. A plain 2s would break a wait above 2s silently: resty's backoff (`retry.go`, `defaultDelayStrategy` and `balanceMinMax`) draws a delay below the maximum and raises any delay below the wait to the wait, so with a 3s wait and a 2s maximum every retry waits exactly 3s and the backoff is gone. With the larger of the two, a raised wait and no maximum gives a fixed wait, which is what the operator set, and a set maximum keeps its `gtefield` check.

The wait resolves by the mirror rule: a zero wait beside a set maximum resolves to `DefaultRetryWaitTime` or the maximum, whichever is smaller. `gtefield` compares the maximum with the raw wait, so a 50ms maximum beside a zero wait passes validation; resolving the wait to a plain 100ms would then raise every delay to 100ms, above the operator's maximum. Neither resolver ever yields a wait above the maximum.

### 3. The Provider wraps a given *http.Client

`Provider` is `func(cfg Config, hc *http.Client) (*resty.Client, error)`, the constitution's shape for a client built per config, taking the client to wrap as httprouter's takes its handlers. It validates the Config, fails with `ErrNilClient` for a nil client rather than let resty build its own transport, and calls `resty.NewWithClient(hc)`. `NewWithClient` keeps the given client as it is; httprestclient calls none of resty's setters that change it (`SetTransport`, `SetTLSClientConfig`, `SetCookieJar`, `SetRedirectPolicy`), so the client injected through httpclient stays exactly as httpclient built it.

`NewProvider` takes no parameters: with logging discarded (Decision 6) the Provider needs nothing from the graph, and the constitution's single-Params rule groups dependencies a constructor has. It's still provided by `Module`, not called directly, so a decoration at the app's root reaches every REST client. No options: there's no per-build setting yet, and adding `opts ...Option` later is additive.

This is a deliberate exception to the constitution's rule that a helper building named instances passes the name to the Provider as an option, as httpclient's `WithName` and httprouter's do. Their Providers have a logger whose records carry the name; this one has no logger and no other per-build setting, so a name option would carry a value nothing reads. `WithName` arrives with request logging, as an additive `opts ...Option`, and `ProvideClient` passes it then.

Standalone use is two calls: httpclient's Provider builds the `*http.Client` from `cfg.Config`, then this Provider wraps it.

### 4. Retry conditions beyond resty's defaults

resty's default condition retries only an error `url.Error.Temporary()` reports as temporary, mostly timeouts, and never a TLS verification failure, an invalid scheme or header, or too many redirects. It doesn't retry 429 or 5xx. When `retry_count` is above zero, the Provider sets the count, the waits and the non-idempotent switch, and adds resty's exported `RetryConditionStatusTooManyRequests` and `RetryConditionStatus5XX` (which skips 501), and a condition of its own for a refused or reset connection (`errors.Is` against `syscall.ECONNREFUSED` or `syscall.ECONNRESET`), which resty's default misses: `syscall.Errno.Temporary()` is true only for EINTR, EMFILE, ENFILE and timeouts, so a backend restarting behind its port was never retried. Decided with Saif in explore, after the earlier library's count-only setup turned out to retry timeouts alone.

Idempotency gates every condition: resty stops before evaluating conditions when the method isn't idempotent and non-idempotent retry isn't allowed, so `retry_allow_non_idempotent` means exactly "POST and PATCH retry too". That includes the connection condition: a refused POST isn't retried unless the switch is on, although a refused connection never reached the server.

resty honours `Retry-After` on 429 and 503 only, and returns its delay before the backoff, so the maximum wait doesn't cap it and there's no hook to clamp it short of replacing resty's retry loop. A server asking for an hour is waited on for an hour, bounded only by the request's context. Accepted and documented: the README tells callers to put a deadline on contexts of requests that retry.

### 5. Timeouts stay httpclient's, per attempt

resty calls `hc.Do` once per attempt, so httpclient's `timeout` (`http.Client.Timeout`) bounds each attempt, and an attempt that times out before the response headers arrive is a temporary error resty retries. One that times out while the body is read isn't: `hc.Do` has already returned, resty reads the body in its response middleware, and that error isn't a `*url.Error`, so no condition sees a temporary error. Checked against rc.4 in review; it stays unretried, since the server may already have acted on the request. resty's own `SetTimeout` stays unset. It's per attempt too: `Client.execute`, which the retry loop calls once per attempt, sends `req.withTimeout()`, a context deadline set for that attempt alone (`client.go` around line 2490, `request.go` `withTimeout`). Two per-attempt timeouts would only let two keys disagree, so httpclient's `timeout` is the one. The caller's context bounds the whole request, retries and waits included. The README states the worst case (attempts × timeout + waits).

### 6. resty's logging is discarded

resty logs through its own printf-style `Logger`. Adapting it to slog would put formatted strings where the constitution wants typed attributes, and its messages (retry warnings, debug dumps) duplicate what request logging middleware will report once httpclient has it. The Provider sets a logger that discards everything, as the earlier library did.

### 7. resty middleware: added once, by the app, through resty

Ordered resty middleware groups were explored and parked with Saif (the shape is in memory, should it return). httprouter's handlers get per-handler Echo middleware through `g.Use()` on a group private to them; resty has no such scope, because the named `*resty.Client` is one instance every consumer injects. Middleware added from each consumer's constructor runs for every consumer, in injection order, which dig shuffles. The README's "Adding resty middleware" section shows the safe form, an `fx.Decorate` on the client's name tag at the app's root (beside `ProvideClient` when that is at the root), which runs once before any consumer gets the client. fx scopes a decoration to the module that declares it and its children, so one declared inside a module reaches only that module's consumers, and the others get the undecorated client.

### 8. resty v3 at its release candidate

`resty.dev/v3` is at `v3.0.0-rc.4` with no final release; v2 (`github.com/go-resty/resty/v2`) is stable but in maintenance. Decided with Saif: v3. httprestclient is pre-1.0, so moving to v3.0.0 final is a dependency bump in a patch or minor release, and its API changes between RCs are the risk accepted. A REST client library beats hand-rolling URL joining, body encoding, retries with jittered backoff and `Retry-After` parsing on net/http.

## Risks / Trade-offs

- [resty v3 changes API before final] → Pinned; the module's own API exposes only `*resty.Client`, so an RC bump touches the Provider, not consumers' wiring.
- [Retry-After uncapped] → Documented; a context deadline bounds it (spec scenario "A long Retry-After under a deadline").
- [A consumer mutates the shared resty client] → resty's setters are lock-protected, so it's safe, but it affects every consumer; the README points at the decorate-once form.

## Migration Plan

One pull request adds the module and its docs, with this change archived on its branch before the PR opens. Merging publishes `http/httprestclient/v0.1.0`. Its in-repo requirements (`http/httpclient` v0.1.0, `config/configvalidator`) are published, so no tier waits.

## Review fixes

Review of the implementation at 3b1d552 plus the uncommitted module found seven issues, all fixed on the branch with tests.

1. A zero wait beside a maximum below 100ms resolved to 100ms, so every wait exceeded the maximum. The wait now resolves to `DefaultRetryWaitTime` or the maximum, whichever is smaller (Decision 2). Tests: `TestConfigResolvesTheWaits`, `TestProviderMaximumBelowTheDefaultWait`.
2. `base_url`'s `url` tag accepted `localhost:8080`, `billing.internal:8080`, `ftp://x` and URLs with a query. It's now `required,http_url,excludesall=?#` (Decision 2). Tests: new `TestConfigValidate` cases.
3. Under fx, a config that didn't come through configloader reported transport problems and REST problems on separate starts. The adapter handed to `httpclient.ProvideClient` now validates the whole Config (Decision 1). Test: `TestProvideClientReportsEveryConfigProblemAtOnce`.
4. Refused and reset connections weren't retried. The Provider adds a condition for `ECONNREFUSED` and `ECONNRESET`, still gated by idempotency (Decision 4). Tests: `TestProviderRetriesARefusedConnection`, `TestProviderRetriesARefusedConnectionOnlyForIdempotentMethods`, `TestProviderRetriesAResetConnection`. resty hands retry hooks a nil error, so each test shows the cause with a `retry_count` 0 control.
5. Checked: a timeout while reading the body isn't retried. No condition added; the spec and README now say "a timeout before the response headers arrive" (Decision 5). Test: `TestProviderDoesNotRetryATimeoutReadingTheBody`.
6. The README said an `fx.Decorate` on the name tag reaches every consumer; it reaches only the declaring module's subtree, so it goes at the app's root (Decision 7, README "Adding resty middleware").
7. `ProvideClient` passes no name option to the Provider, against the constitution's rule for helpers that build named instances. Kept, and recorded as an exception in Decision 3.

Also seen in review, and documented rather than worked around since it's resty's behaviour: without `SetResult` or `SetResultError`, resty reads a response body lazily in `Response.String()` and `Bytes()` and discards a read error (`response.go`, `readIfRequired`), so a body cut off by the timeout or a reset comes back empty or truncated with no error. The README's "Read bodies in a way that reports errors" says to decode through `SetResult` or read `res.Body` and check the error.

## What actually happened

- **Shipped as designed, plus the review fixes above**, on branch `add-httprestclient`: the proposal (3b1d552) and the module (4e19ec6), archived on the same branch before the PR opened. Merging publishes `http/httprestclient/v0.1.0`.
- **Deviations from the original design:** both retry waits now resolve against each other (a zero wait is capped by a set maximum, a zero maximum is raised to the wait); `base_url` is restricted to http and https without a query or fragment; the fx adapter validates the whole Config; refused and reset connections retry; and the timeout that retries is narrowed to one before the response headers arrive.
- **Test-only requirement:** `config/configloader` is in go.mod for the one-block loading scenario, as in httpclient.
- **Rationale rolled up** into docs/http.md's "httprestclient is a layer over httpclient" section (Decisions 1, 2, 4 and 5).

Follow-ups left open:

- `WithName` on the Provider arrives with request logging (Decision 3's exception).
- Ordered resty and Echo middleware stay parked as one later change covering httprestclient and httprouter.
- `Retry-After` stays uncapped while resty offers no hook to clamp it.
- The connection condition matches Unix errno values; on Windows, Go's `syscall.ECONNREFUSED` isn't Winsock's, so a refused connection there isn't retried.
