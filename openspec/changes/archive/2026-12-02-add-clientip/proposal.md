# Proposal

## Why

Behind a proxy, a request's remote address is the proxy's, so access logs, rate limits and `c.RealIP()` all see the proxy instead of the caller. The earlier library solved this in `http/server` with `trusted_proxies` and `server.ClientIP`, which add-httprouter left behind (its Decision 9), keeping `RealIP` on the remote address until httpserver could resolve the client IP itself. Every server behind a load balancer needs it, so it belongs to httpserver, and httprouter needs it to give handlers the real caller.

## What Changes

- New package `http/httpserver/clientip`, inside the httpserver module:
  - **`TrustedProxies`**, the operator's trust settings: `cloudflare`, `loopback`, `link_local` and `private` switches, all off by default, and `additional`, a list of IP addresses or CIDR ranges. The Cloudflare ranges come from realclientip-go's own list.
  - **A resolver** built from `TrustedProxies`. It treats the remote address as the last hop: when the remote address isn't trusted, the client IP is the remote address and `X-Forwarded-For` is ignored. Otherwise it takes the rightmost of the last 20 `X-Forwarded-For` entries that falls outside the trusted ranges, and falls back to the remote address without its port when the header is missing or every entry it looks at is trusted.
  - **`FromRequest(r *http.Request) string`**, which resolves the client IP using the resolver of the server that served `r`, or returns the remote address for a request no server served. Its signature matches Echo's `IPExtractor`.
- httpserver:
  - `Config` gains `TrustedProxies` under the `trusted_proxies` key. Each `additional` entry is checked with validation tags, so a bad entry fails startup and is reported alongside the config's other tag errors.
  - The Provider builds one resolver per server, and the server puts it on the context every request starts with. This is not middleware, so the client IP is available everywhere: to every middleware whatever its order, and outside the chain.
- httprouter: the Provider sets `e.IPExtractor = clientip.FromRequest`, so `c.RealIP()` follows the serving server's trusted proxies. A router served outside httpserver, or one whose server trusts nothing, still reports the remote address.
- `docs/client-ip.md` explains how the client IP is resolved, which proxies to trust (every hop that appends to the header, the ingress included), what the header looks like when a load balancer translates addresses, and the preconditions for trusting Cloudflare.

## Capabilities

### New Capabilities

None. clientip is a package of the httpserver module, and its behaviour is specified under httpserver.

### Modified Capabilities

- `httpserver`: a server's config takes trusted proxies. Every request the server serves resolves its client IP from `X-Forwarded-For` through those proxies, honouring the header only when the remote address is trusted, and falls back to the remote address. Malformed `additional` entries fail startup.
- `httprouter`: the client IP a handler sees follows the serving server's trusted proxies, instead of always being the remote address.

## Impact

- **`http/httpserver`:** the exported API changes:
  - the new `clientip` package, with `TrustedProxies`, the resolver and its constructor, a context helper the server uses, `FromRequest` and an invalid-proxy sentinel;
  - `Config.TrustedProxies`.

  Internally, the Provider builds the resolver and `Server.httpServer` adds it to the base context. `clientip` is a utility package, so it has no `Module`, no runner and no `Config` of its own beyond `TrustedProxies`. VERSION gets a minor bump.
- **`http/httprouter`:** the exported API doesn't change; the Provider sets `IPExtractor` internally. Its go.mod requires the httpserver release that includes `clientip`, and its README and Provider doc change. VERSION gets a minor bump, because the go.mod raises a sibling's minor version.
- **New dependency:** `github.com/realclientip/realclientip-go` in httpserver, for the trusted-range lookup and Cloudflare's ranges.
- **Docs and repo files:** `docs/client-ip.md` (new), linked from `docs/http.md`. In the root `README.md`, httpserver's row mentions client IP.
- **Release:** httpserver first, then httprouter in a second pull request once that httpserver version is published. Both build on add-configvalue's httpserver 0.3.0, which is released (`http/httpserver/v0.3.0`).
