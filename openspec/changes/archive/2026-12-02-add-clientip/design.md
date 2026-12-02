# Design

## Context

See proposal.md (Why). Current state:

- `Server.httpServer` (`http/httpserver/server.go`) already gives every request a base context: `context.WithoutCancel(ctx)` of the serve context, through `http.Server.BaseContext`. A value added there reaches every request, from the first middleware in the chain onwards.
- The Provider (`http/httpserver/provider.go`) validates the Config through configvalidator, then builds the TLS configuration once per server. A failure there fails the build, and under fx it fails startup, naming the server.
- httprouter's Provider leaves `e.IPExtractor` unset, so Echo v5's `c.RealIP()` returns the remote address's host (add-httprouter, Decision 9).
- The source is go-modules' `http/server/clientip.go` and `docs/client-ip.md` on `origin/HEAD` (`1093d72`). The behaviour is ported as it is, with one deviation: the remote address must be trusted before the header is read (Decision 9). The packaging changes too: here it's a package of httpserver, not part of the server package.

## Goals / Non-Goals

**Goals:**

- One resolver of the client IP for every server, whatever routes inside it, and one function an Echo router and plain net/http middleware both call.
- No cost on requests that never ask for the client IP.

**Non-Goals:**

- `Forwarded` (RFC 7239), `X-Real-IP` and `CF-Connecting-IP`. Only `X-Forwarded-For` is read. Combining strategies across several headers opens spoofing, as realclientip's docs warn; one header plus the remote-address fallback is safe. Another header can come later if a deployment needs it.
- Fixed range presets for providers other than Cloudflare, and ranges fetched at runtime (AWS's `ip-ranges.json`, say). `additional` covers any fixed proxy. A list that changes all the time needs a fetch, refresh and failure design of its own.
- An access log. When one is ported, it calls `clientip.FromRequest` like anything else.

## Decisions

### 1. A package inside httpserver, not a module

`http/httpserver/clientip` is a package of the httpserver module, as `telemetry/trace` is of telemetry. httpserver imports it: `Config` embeds its `TrustedProxies`, and `Server` carries its resolver. Consumers import it to read the client IP. A separate module would need its own release in step with httpserver for every change to the config's shape, and nothing else would use it. clientip is a utility package with no state to wire, so it has no `Module`. It's documented in httpserver's README, under its own heading, as telemetry documents `trace`.

### 2. Carried on the request's context, not a middleware

The Provider builds the server's `clientip.Resolver` and stores it on the `Server`. `httpServer` adds it to the base context with `clientip.NewContext`. `clientip.FromRequest(r)` reads it back and resolves each time it's called.

Rejected: a middleware that resolves once and stores the result. It runs at one order, so middleware before it sees no client IP, and the app would have to order it against every other middleware. go-modules also tried wrapping the handler, and review found it hid a `ServeMux` from tracing instrumentation and copied every request, which broke net/http's multipart clean-up and trailers (go-modules `docs/client-ip.md`, "It isn't a wrapper"). The context costs nothing until something asks.

The base context still drops the serve context's cancellation, as today; the resolver is just one more value on it.

### 3. Exported surface

- `TrustedProxies`: `Cloudflare`, `Loopback`, `LinkLocal`, `Private` (`bool`) and `Additional` (`[]string`, tagged `validate:"dive,ip|cidr"`), with mapstructure keys `cloudflare`, `loopback`, `link_local`, `private` and `additional`.
- `Resolver`, a struct that hides realclientip's `Strategy`. Its zero value resolves to the remote address, so a `Server` built without one, as in tests, behaves like one that trusts nothing.
- `New(TrustedProxies) (Resolver, error)`: builds the trusted ranges. It returns `ErrInvalidTrustedProxy`, naming the entry and its index, for a bad `Additional` entry. Under the Provider the tags have already rejected such an entry, but `New` is also the way in for a caller building a resolver for a server of its own that it never validated.
- `(Resolver).ClientIP(r *http.Request) string`: resolves with this resolver, for a caller serving without httpserver.
- `NewContext(ctx, Resolver) context.Context`, which the server uses, and `FromRequest(r *http.Request) string`, which every consumer uses.

`FromRequest` is named so that it doesn't repeat the package name (`clientip.ClientIP`), as the constitution requires. Its type is `func(*http.Request) string`, which is assignable to `echo.IPExtractor` without an adapter.

`FromRequest` is treated as the package's entry point, since it's what most callers use, so `clientip.go` holds it with `NewContext` and the package doc. `New` is `Resolver`'s constructor and sits with it in `resolver.go`.

### 4. Malformed entries are tag failures

`Additional`'s `dive,ip|cidr` tags report a bad entry as `trusted_proxies.additional[N]`, along with the config's other tag problems, in one pass. This follows the parked plan to move httpserver's timeout checks to tags. go-modules checked entries in a `Validate` method, which configvalidator skips when any tag fails. The validator's `ip` and `cidr` rules parse with `net.ParseIP` and `net.ParseCIDR`, as realclientip does, and both reject zones, so whatever the tags accept, `New` parses. The Provider wraps a `New` error as it wraps tlsconfig's.

### 5. realclientip-go for the lookup and Cloudflare's ranges

Its rightmost-trusted-range strategy reads `X-Forwarded-For` across all its lines and handles entries with ports, IPv4-mapped IPv6 and zones. Writing that by hand is exactly the fiddly parsing the constitution reserves for a library. It's standard library only and small. It hasn't released since v1.0.0 (April 2022), but its behaviour is settled, and nothing in it depends on outside state except the Cloudflare list.

The Cloudflare ranges come from its `ranges.Cloudflare`. That list matches go-modules' `http/cloudflareips/ips.txt` exactly, and that file was refreshed on 2026-10-16. `New` copies it, because `ranges.Cloudflare` is an exported variable. Owning a list (go-modules' `cloudflareips` module) was rejected: Cloudflare hasn't changed its ranges since 2022, and a stale list fails safely (Risks).

### 6. No package-level state

The loopback (`127.0.0.0/8`, `::1/128`), link-local (`169.254.0.0/16`, `fe80::/10`) and private (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`) ranges are built inside `New` from literals, not kept in package variables, to keep the constitution's no-global-mutable-state rule. go-modules kept them in `var`s.

### 7. The forwarding header is cut to its last 20 entries

go-modules' `lastForwarded` is ported as it is. realclientip allocates for each entry it parses, so a forged header near net/http's 1 MB limit would otherwise cost milliseconds and megabytes on every call. Only the last 20 entries count, across all lines. Results differ only behind more than 20 trusted proxies in a row. If the header has 20 entries or fewer, it's passed through without being copied.

### 8. httprouter sets the extractor

httprouter's Provider sets `e.IPExtractor = clientip.FromRequest`. httprouter already imports httpserver, so this adds no dependency. A router served outside httpserver gets the remote address, the same as today. The README line "c.RealIP() is the remote address's host" and the Provider doc change to say the server's trusted proxies decide it. The `RealIP` test in `provider_test.go` keeps its forged-header case and gains one served through httpserver with Cloudflare trusted.

### 9. The remote address is the last hop, and must be trusted

The resolver reads `X-Forwarded-For` only when the remote address is inside the trusted ranges. Otherwise the client IP is the remote address. This is nginx's `set_real_ip_from` model, and Echo's own `ExtractIPFromXFFHeader` checks the peer the same way.

go-modules never checked the remote address: realclientip's range strategy ignores it, and its docs said to enable `cloudflare` alone because "Traefik is the remote peer, so it needs no entry". That leaves the app trusting the network: any caller that reaches the listener without passing the ingress (a NodePort or load balancer that keeps source addresses, an exposed pod, a routing mistake) can forge the header. Checking the peer costs one parse and one range lookup, and moves that assumption into the app.

The check runs before realclientip's strategy, against the same `[]net.IPNet` `New` hands the strategy, so the peer check and the header walk can't disagree about what's trusted. The remote address's host is parsed as realclientip parses it (`RemoteAddrStrategy`), so ports, IPv6 brackets and zones are handled the same way.

The operator now lists the ingress. Ingress pods move, so that's a range: a subnet in `additional`, or `private` when nothing narrower holds. The common shape, Cloudflare in front of a cloud load balancer that translates source addresses in front of an in-cluster ingress, needs `cloudflare` and `private`: the header arrives as `<client>, <load balancer>`, the load balancer and the ingress are both private, and Cloudflare's edge address never reaches the header (spec scenario "Behind Cloudflare, a translating load balancer and an ingress").

Rejected: appending the remote address to the header and walking once. Same result, but it copies the header on every call.

### Cost

`FromRequest` costs one context lookup, a parse and range lookup of the remote address, a count of commas across the header, and realclientip's parse: one slice plus one `net.IPAddr` per entry, at most 20. It runs only when something calls it: `c.RealIP()`, a rate limiter, an access log. A server that trusts nothing, or a request from an untrusted peer, skips the header entirely.

### Docs rollup

Two topics carry over to `docs/client-ip.md` in this change: why the resolver is carried on the context (Decision 2) and the bound (Decision 7). go-modules' "What to enable" guidance and the Cloudflare preconditions carry over too, rewritten for Decision 9: trust every hop that appends to the header and the ingress that forwards to the server; check a real header before choosing; behind a load balancer that translates addresses, Cloudflare's edge never appears, so the Cloudflare guarantee has to be enforced at the edge (authenticated origin pulls, or a firewall that admits only Cloudflare). Nothing specific to Idio's deployment, its address blocks included. `docs/http.md` gets a pointer to it.

## Risks / Trade-offs

- [Cloudflare adds a range and realclientip never updates] → Requests through the new range resolve to Cloudflare's edge address: wrong, but not forged. The operator adds the range to `additional` straight away. If that ever happens, switch to an owned list (go-modules' `cloudflareips`) as a patch release.
- [An operator trusts Cloudflare while the origin is reachable outside their zone] → Anyone with a Cloudflare Worker can set `X-Forwarded-For`. `docs/client-ip.md` lists the preconditions (authenticated origin pulls or a zone-only firewall), and the README links to them.
- [An operator enables `private` with no internal proxy that appends] → Internal callers resolve to the ingress instead of themselves. The docs say to enable only proxies that append to the header.
- [An operator trusts Cloudflare but not the ingress] → The peer check fails, and every request resolves to the ingress: wrong, but not forged. The docs say to list the ingress's range, and the README's `trusted_proxies` section says it.
- [A load balancer translates source addresses, so Cloudflare's edge never reaches the header] → With `cloudflare` alone, every request resolves to the load balancer. With `private` as well, it resolves correctly, but the app can't tell a request that came through Cloudflare from one sent straight to the load balancer. The docs say the Cloudflare guarantee then lives at the edge.
- [`private` trusts the whole cluster] → With `private` on, any pod or node that reaches the listener can still forge the header; the peer check only rejects callers outside the trusted ranges. The docs say so, and point at a narrower `additional` range or a NetworkPolicy where it matters.
- [An unparseable entry just right of the real client] → Resolves to the remote address, as realclientip does, rather than skipping it. Trusted proxies append valid addresses, so this only happens with a misbehaving proxy (spec scenario "An unparseable entry where the client should be").
- [A handler swaps in `context.Background()`] → It gets the remote address. That's documented, and matches go-modules.
- [An X-Forwarded-For entry carries an IPv6 zone] → `Resolver.ClientIP` returns it with the zone attached, as realclientip does (`198.51.100.1%evil` behind a trusted loopback peer). A trusted proxy appends the address it saw, so this is reachable only when a trusted proxy passes the client's header through without appending, and then the client can already claim any IP. Noted, not acted on.

## Migration Plan

- No operator action. Without `trusted_proxies`, every server trusts nothing and resolves to the remote address, which is what httprouter's `RealIP` already returns. An operator coming from go-modules' config adds the ingress's range (Decision 9).
- Release order: add-configvalue's httpserver 0.3.0 is released (`http/httpserver/v0.3.0`). This change's httpserver minor release (0.4.0) builds on it. httprouter's go.mod can require it only once it's published, so httprouter's part goes in a second pull request.
- Rollback: unset `trusted_proxies`, and the remote address comes back.

## Fixes from code review

Review of the httpserver part (groups 1 to 3) at `7f482f5`:

- `http/httpserver/README.md` said httprouter sets Echo's `IPExtractor`, but that wiring is group 4, a separate pull request after httpserver 0.4.0 publishes. The claim is dropped; task 4.4 adds httprouter's wording when it lands.
- `clientip.New` returned an error for parsing the built-in ranges, which can't fail (literals plus `ranges.Cloudflare`), and used `realclientip.Must`, which can't panic (the header is fixed and the ranges are non-empty there) and whose panic text lacks the package-and-function prefix. Both are now invariant panics prefixed `clientip: New: `, and only `Additional` entries return errors (`ErrInvalidTrustedProxy`). The resolver keeps the concrete `RightmostTrustedRangeStrategy` rather than the `Strategy` interface. The unreachable paths have no tests.
- `TestServerResolvesTheClientIPWhileServing` closed the response body only after a successful read, so a failed read leaked the connection. It now defers the close straight after `Do`, as `fetch` in `helpers_test.go` does.
- An IPv6 zone on an `X-Forwarded-For` entry survives resolution: recorded in Risks / Trade-offs, noted, not acted on.
- `FromRequest` is the package's entry point, so it stays in `clientip.go` while `New` stays with `Resolver`: recorded under Decision 3.

## What happened

Shipped in two pull requests, as the Migration Plan says: httpserver in #45 (`http/httpserver/v0.4.0`, review fixes above included), then httprouter, which raises its httpserver requirement from v0.2.0 straight to v0.4.0 and releases as 0.2.0. Skipping the breaking 0.3.0 needed no compile fixes in httprouter.

Deviations from the design and tasks:

- The change is archived in the httprouter pull request, not after it merges as the tasks' workflow note planned, so the archive and the last code land together.
- httprouter sets the extractor through `echo.Config.IPExtractor` in its `echo.NewWithConfig` call, beside the router's other Echo settings, rather than assigning `e.IPExtractor` afterwards. The effect is the same (Decision 8).
- httprouter's README row listing the squashed httpserver keys gains `trusted_proxies`, beyond task 4.4's `c.RealIP()` line.
- The new httpserver server tests are named `TestServer…` so task 3.4's `-run` filter selects them, and the spec scenario that swaps in `context.Background()` carries a `nolint:usetesting` directive with its reason.
- Tests beyond the task list: a trusted peer with no header, an IPv6 peer trusted through `additional`, the 20-entry bound counted across header lines, and loading every `trusted_proxies` key through configloader. Removing the extractor from httprouter's Provider fails both of its trusted-proxy tests, which shows they exercise the wiring.

Follow-ups left open:

- httpserver's README says an Echo router served by httpserver gets the client IP, but doesn't name httprouter, since saying so would have needed another httpserver release. Add it with httpserver's next change.
- `tls/tlsconfig`'s `TestEndToEnd` failed once during the cross-module sweep with "connection reset by peer" in place of "remote error: tls: bad certificate", and passed on every rerun. It's untouched by this change; it looks like a race between the server's rejection and the client's write, worth hardening on its own.
- Cloudflare's ranges come from realclientip-go v1.0.0, which hasn't released since 2022. If Cloudflare adds a range, switch to an owned list as a patch release (Risks / Trade-offs).
