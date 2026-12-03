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

`ProvideClient(name, config, anns...)` provides the constructor's Config privately under `name:"httprestclient:config::provided:<name>"`, registers `httpclient.ProvideClient(name, func(cfg Config) httpclient.Config { return cfg.Config })`, and provides the REST client under `NameTag(name)` (`name:"httprestclient:client:<name>"`), built through the app's Provider from the Config and the injected `*http.Client` tagged `httpclient.NameTag(name)`. The client is httpclient's in every respect but its wrapper: RoundTripper middleware comes through `httpclient.ProvideMiddleware(name, ...)`, its records carry `client=<name>`, and httpclient's checks for duplicate names apply.

The constitution's exception for a module that is a layer over a sibling (httprouter over httpserver) covers the import. The alternative, a REST constructor that takes an already-declared httpclient client, puts one client in two declarations with its name in three places, as docs/http.md says of httprouter.

Unlike httprouter's `ProvideServer`, this helper takes `anns ...fx.Annotation`, applied to the config constructor after its own: it has no variadic of constructors, so the constitution's rule for helpers that build named instances applies. httpclient's unknown-name check has nothing to check here, since this module adds no per-name groups; an invalid name fails with httprestclient's own `ErrInvalidName` before httpclient sees it.

### 2. The Config embeds httpclient's and has no Validate

`Config` embeds `httpclient.Config` with `mapstructure:",squash"` and adds `base_url` (`required,url`), `retry_count` (`gte=0`), `retry_wait_time` (`gte=0`), `retry_max_wait_time` (`omitempty,gte=0,gtefield=RetryWaitTime`) and `retry_allow_non_idempotent`. `DefaultRetryWaitTime` (100ms) and `DefaultRetryMaxWaitTime` (2s) come with unexported resolvers, as go-modules had them.

It has no `Validate`, deliberately: configvalidator calls only the outermost Validator in a branch and skips one when a tag beneath it fails. A `Validate` here would hide tlsconfig's beneath the embedded Config, and be hidden itself by any failing tag (httpclient's design, Decision 7, and docs/http.md, "Every config problem at once"). With tags alone, every problem in the block is reported in one pass. Roll the "a layer stays tag-only" point into docs/http.md at archive.

`omitempty` on the maximum lets it stay zero beside a non-zero wait. A zero maximum resolves to `DefaultRetryMaxWaitTime` or the resolved wait, whichever is larger. A plain 2s would break a wait above 2s silently: resty's backoff (`retry.go`, `defaultDelayStrategy` and `balanceMinMax`) draws a delay below the maximum and raises any delay below the wait to the wait, so with a 3s wait and a 2s maximum every retry waits exactly 3s and the backoff is gone. With the larger of the two, a raised wait and no maximum gives a fixed wait, which is what the operator set, and a set maximum keeps its `gtefield` check.

### 3. The Provider wraps a given *http.Client

`Provider` is `func(cfg Config, hc *http.Client) (*resty.Client, error)`, the constitution's shape for a client built per config, taking the client to wrap as httprouter's takes its handlers. It validates the Config, fails with `ErrNilClient` for a nil client rather than let resty build its own transport, and calls `resty.NewWithClient(hc)`. `NewWithClient` keeps the given client as it is; httprestclient calls none of resty's setters that change it (`SetTransport`, `SetTLSClientConfig`, `SetCookieJar`, `SetRedirectPolicy`), so the client injected through httpclient stays exactly as httpclient built it.

`NewProvider` takes no parameters: with logging discarded (Decision 6) the Provider needs nothing from the graph, and the constitution's single-Params rule groups dependencies a constructor has. It's still provided by `Module`, not called directly, so a decoration at the app's root reaches every REST client. No options: there's no per-build setting yet, and adding `opts ...Option` later is additive.

Standalone use is two calls: httpclient's Provider builds the `*http.Client` from `cfg.Config`, then this Provider wraps it.

### 4. Retry conditions beyond resty's defaults

resty's default condition retries only an error `url.Error.Temporary()` reports as temporary, mostly timeouts, and never a TLS verification failure, an invalid scheme or header, or too many redirects. It doesn't retry 429 or 5xx. When `retry_count` is above zero, the Provider sets the count, the waits and the non-idempotent switch, and adds resty's exported `RetryConditionStatusTooManyRequests` and `RetryConditionStatus5XX` (which skips 501). Decided with Saif in explore, after go-modules' count-only setup turned out to retry timeouts alone.

Idempotency gates every condition: resty stops before evaluating conditions when the method isn't idempotent and non-idempotent retry isn't allowed, so `retry_allow_non_idempotent` means exactly "POST and PATCH retry too".

resty honours `Retry-After` on 429 and 503 only, and returns its delay before the backoff, so the maximum wait doesn't cap it and there's no hook to clamp it short of replacing resty's retry loop. A server asking for an hour is waited on for an hour, bounded only by the request's context. Accepted and documented: the README tells callers to put a deadline on contexts of requests that retry.

### 5. Timeouts stay httpclient's, per attempt

resty calls `hc.Do` once per attempt, so httpclient's `timeout` (`http.Client.Timeout`) bounds each attempt, and a timed-out attempt is a temporary error resty retries. resty's own `SetTimeout` stays unset. It's per attempt too: `Client.execute`, which the retry loop calls once per attempt, sends `req.withTimeout()`, a context deadline set for that attempt alone (`client.go` around line 2490, `request.go` `withTimeout`). Two per-attempt timeouts would only let two keys disagree, so httpclient's `timeout` is the one. The caller's context bounds the whole request, retries and waits included. The README states the worst case (attempts × timeout + waits).

### 6. resty's logging is discarded

resty logs through its own printf-style `Logger`. Adapting it to slog would put formatted strings where the constitution wants typed attributes, and its messages (retry warnings, debug dumps) duplicate what request logging middleware will report once httpclient has it. The Provider sets a logger that discards everything, as go-modules did.

### 7. resty middleware: added once, by the app, through resty

Ordered resty middleware groups were explored and parked with Saif (the shape is in memory, should it return). httprouter's handlers get per-handler Echo middleware through `g.Use()` on a group private to them; resty has no such scope, because the named `*resty.Client` is one instance every consumer injects. Middleware added from each consumer's constructor runs for every consumer, in injection order, which dig shuffles. The README's "Adding resty middleware" section shows the safe form, an `fx.Decorate` on the client's name tag, which runs once before any consumer gets the client.

### 8. resty v3 at its release candidate

`resty.dev/v3` is at `v3.0.0-rc.4` with no final release; v2 (`github.com/go-resty/resty/v2`) is stable but in maintenance. Decided with Saif: v3. httprestclient is pre-1.0, so moving to v3.0.0 final is a dependency bump in a patch or minor release, and its API changes between RCs are the risk accepted. A REST client library beats hand-rolling URL joining, body encoding, retries with jittered backoff and `Retry-After` parsing on net/http.

## Risks / Trade-offs

- [resty v3 changes API before final] → Pinned; the module's own API exposes only `*resty.Client`, so an RC bump touches the Provider, not consumers' wiring.
- [Retry-After uncapped] → Documented; a context deadline bounds it (spec scenario "A long Retry-After under a deadline").
- [A consumer mutates the shared resty client] → resty's setters are lock-protected, so it's safe, but it affects every consumer; the README points at the decorate-once form.

## Migration Plan

One pull request adds the module and its docs, with this change archived on its branch before the PR opens. Merging publishes `http/httprestclient/v0.1.0`. Its in-repo requirements (`http/httpclient` v0.1.0, `config/configvalidator`) are published, so no tier waits.
