# Client IP

httpserver resolves a client IP for every request it serves, from the server's `trusted_proxies`, the request's remote address and its `X-Forwarded-For`. [http/httpserver/README.md](../http/httpserver/README.md#trusted_proxies) lists the keys and says how to call `clientip.FromRequest`. This page says why resolution works the way it does and what to trust. The full discussion, including the alternatives rejected and the code review, is in the archived [add-clientip](../openspec/changes/archive/2026-12-02-add-clientip/design.md) change.

## Resolved on demand, from the context

The Provider builds one `clientip.Resolver` per server from its `trusted_proxies`, and `Serve` puts it on the base context every request starts with. `clientip.FromRequest(r)` reads it back and resolves each time it's called. A request that never asks costs nothing, and one that does pays for one context lookup, a parse and range check of the remote address, and a parse of at most 20 header entries.

It isn't middleware. A middleware that resolved once and stored the result would run at one order, so middleware before it would see no client IP, and every app would have to order it against everything else. Wrapping the handler was tried in go-modules and reviewed out: it hid a `ServeMux` from tracing instrumentation that special-cases a bare mux, and it copied every request, which broke net/http's multipart temp-file clean-up and its trailers, both of which act only on net/http's own request. The context reaches the outermost middleware and everything inside it, and copies nothing.

A request no server served, such as one built in a test, resolves to its remote address. So does one whose context a handler replaced with one not derived from it, such as `context.Background()`.

## The remote address is the last hop

The remote address is the one hop nothing can forge, so resolution starts there. When it isn't inside the trusted ranges, the client IP is the remote address and `X-Forwarded-For` is ignored. When it is, the resolver reads the header from the right, across all its lines, skips the entries inside the trusted ranges, and takes the first one outside them. It falls back to the remote address, without its port, when the header is missing, when every entry it looks at is trusted, or when the rightmost untrusted entry doesn't parse. The walk uses [realclientip-go](https://github.com/realclientip/realclientip-go)'s trusted-range strategy, which handles ports, IPv6 brackets, IPv4-mapped addresses and zones.

Each entry a trusted proxy appended is honest; anything left of the last trusted entry may have come from the client. Checking the remote address first matters because the strategy on its own never looks at it: without the check, any caller that reached the listener without passing the ingress (a load balancer or NodePort that keeps source addresses, an exposed pod, a routing mistake) could forge the header and be believed. This is nginx's `set_real_ip_from` model, and Echo's own `ExtractIPFromXFFHeader` checks the peer the same way. go-modules didn't check it, and told operators the ingress needed no entry; here the ingress has to be trusted.

The peer check and the header walk use the same parsed ranges, so they can't disagree about what's trusted.

## Only the last 20 entries count

realclientip allocates for every entry it parses, so a forged header near net/http's 1 MB limit would otherwise cost milliseconds and megabytes on every call. The resolver keeps only the last 20 entries, counted across every line, before handing the header over; a header with 20 or fewer is passed through without being copied. The remote address is checked on its own and doesn't count. The result differs only behind more than 20 trusted proxies in a row, which falls back to the remote address.

## Which proxies to trust

Trust every hop that appends to `X-Forwarded-For`, and the ingress that forwards to the server.

- **Trust the ingress.** It's the remote address, and an untrusted remote address means the header is ignored: every request resolves to the ingress. Ingress pods move, so give it as a range: a subnet in `additional`, or `private` when nothing narrower holds.
- **Trust only proxies that append.** A trusted range that also holds real callers makes those callers' own addresses look like proxies, and they resolve to the next hop out instead.
- **Configure each server on its own.** A public server behind a CDN and an internal port reached directly need different settings.
- **Check a real header before choosing.** Log the raw `X-Forwarded-For` and remote address of a request sent through the public hostname with a forged `X-Forwarded-For: 6.6.6.6`, and see which hops appear. Once configured, confirm `clientip.FromRequest` returns your own address, neither `6.6.6.6` nor a proxy's.

### Cloudflare in front of a load balancer that translates addresses

A common shape is Cloudflare, then a cloud load balancer that translates source addresses, then an in-cluster ingress, then the server. The load balancer opens its own connection to the ingress, so the ingress sees the load balancer as its peer, not Cloudflare's edge:

```text
client             X-Forwarded-For: 6.6.6.6                 (forged, or absent)
  → Cloudflare     appends the client:   6.6.6.6, 203.0.113.7
  → load balancer  translates the source address; appends nothing
  → ingress        appends its peer:     6.6.6.6, 203.0.113.7, 10.1.2.3
  → server         remote address: the ingress, 10.42.0.15
```

Enable `cloudflare` and `private`. The ingress at `10.42.0.15` is private, so the header is read; `10.1.2.3`, the load balancer, is private and skipped; `203.0.113.7` is the client. Cloudflare's edge address never reaches the header, so `cloudflare` matters only for paths where it does. With `cloudflare` alone, every request resolves to the ingress.

The app can't tell a request that came through Cloudflare from one sent straight to the load balancer, because both arrive as the load balancer. The Cloudflare guarantee then has to be enforced at the edge, as the preconditions below say.

### What `private` still trusts

`private` trusts every address in the private ranges, which in a cluster is every pod and node. The peer check rejects callers outside the trusted ranges, but any pod that can reach the listener can still set `X-Forwarded-For` and be believed. Where that matters, trust a narrower range in `additional`, such as the ingress's subnet, or let only the ingress reach the server with a NetworkPolicy.

## Preconditions

Trusting Cloudflare's ranges is safe only when these hold:

1. **Nothing reaches the server except through the proxies you trust.** For pods, only the ingress should reach them, for example through a NetworkPolicy.
2. **Only your own Cloudflare zone can reach the origin**, through authenticated origin pulls or a firewall that admits only your zone. Cloudflare's ranges identify Cloudflare, not your account, and any Cloudflare customer's Worker can set `X-Forwarded-For`. When a load balancer translates addresses, Cloudflare's edge never reaches the app, so this check can only live at the edge.
3. **The ingress must pass the header on.** Ingresses commonly drop incoming `X-Forwarded-*` headers from peers they don't trust (Traefik's `forwardedHeaders.trustedIPs`, for one). Unless the ingress trusts the hop in front of it, the server sees only that hop's address, every entry is trusted, and every request resolves to the ingress.

Cloudflare's ranges come from realclientip-go's list, copied when the resolver is built. If Cloudflare adds a range that list lacks, requests through it resolve to Cloudflare's edge: wrong, but not forged. Add the range to `additional` until the list catches up.

## Only X-Forwarded-For

`Forwarded` (RFC 7239), `X-Real-IP` and `CF-Connecting-IP` aren't read. realclientip's docs warn that combining strategies across several headers opens spoofing; one header plus the remote-address fallback is safe. Another header can come later if a deployment needs it.
