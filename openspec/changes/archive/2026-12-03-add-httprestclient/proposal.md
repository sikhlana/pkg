## Why

`http/httpclient` gives an app named net/http clients with operator-tuned transports, but every caller still joins URLs, encodes bodies and decides what to retry by hand. The earlier library's `http/client` solved that with resty, but built resty's transport itself and left retry conditions at resty's defaults, which retry timeouts only. This change adds `http/httprestclient`, a resty layer over httpclient, as httprouter is a layer over httpserver: one call declares a client, its base URL and its retry policy, and the transport, TLS, proxy and RoundTripper middleware stay httpclient's.

## What Changes

- New module `http/httprestclient` (`github.com/sikhlana/pkg/http/httprestclient`), starting at 0.1.0, on `resty.dev/v3`, pinned to its current release candidate:
  - **Config.** Embeds `httpclient.Config`, squashed, so a client's transport keys and its REST keys sit in one block. Adds a required `base_url`, `retry_count` (0 turns retry off), `retry_wait_time` and `retry_max_wait_time` (100ms when zero, and 2s or the wait, whichever is larger), and `retry_allow_non_idempotent`. Every check is a validate tag, so every problem, the embedded TLS section's included, is reported at once.
  - **Provider.** Builds a `*resty.Client` from a Config and the `*http.Client` it wraps, with the base URL, the retry policy and resty's own logging discarded. The one way to build a REST client, standalone or under fx.
  - **Retry.** With `retry_count` above zero, a request retries on a temporary network error, a 429 and a 5xx other than 501, with backoff, and on a 429 or 503 the wait its `Retry-After` asks for. Only idempotent methods retry unless `retry_allow_non_idempotent` is set.
  - **`ProvideClient(name, config)`.** Declares the httpclient client `name` from the embedded Config, and provides the REST client wrapping it under its own name tag. The client then takes RoundTripper middleware through httpclient's own `ProvideMiddleware(name, ...)`.
- Left out: resty request and response middleware as ordered groups (parked together with Echo middleware for httprouter; the README says how to add resty middleware once), request logging (it comes to httpclient later), lifecycle hooks, and resty's own timeout (httpclient's bounds each attempt).

## Capabilities

### New Capabilities

- `httprestclient`: a REST client declared in one call over an httpclient client of the same name; config validation including the embedded client's, every problem at once; relative URLs joined under the base URL; retry off by default, and when on, retrying temporary network errors, 429 and 5xx other than 501 with bounded backoff, and `Retry-After` honoured on 429 and 503; non-idempotent methods retried only when the operator allows it; the overall timeout bounding each attempt; RoundTripper middleware running on every attempt; resty logging nothing; invalid names failing startup.

### Modified Capabilities

None. httpclient's behaviour doesn't change; httprestclient only uses its existing API.

## Impact

- **`http/httprestclient` (new module):** all of its exported API is new. Exposure shape: Provider, for a `*resty.Client` built per Config around a given `*http.Client`, with `ProvideClient` building one per named client. It has a `Module` and a `Config`, and no runner: a client owns no loop.
- **`http/httpclient`:** untouched; exported API unchanged. httprestclient requires its published v0.1.0.
- **New dependency:** `resty.dev/v3` at `v3.0.0-rc.4`. In-repo: `http/httpclient` and `config/configvalidator`.
- **Docs and repo files:** `docs/http.md` (a section on httprestclient), `README.md` (a Modules row), `go.work` (`use ./http/httprestclient`).
- **Release:** one pull request, with this change archived on its branch. Merging publishes `http/httprestclient/v0.1.0`.
