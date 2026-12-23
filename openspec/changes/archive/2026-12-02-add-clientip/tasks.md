# Tasks

## 1. Branch and dependency

No mocked interface changes, so there's no go generate task. Nothing is copied from the earlier library: every block is rewritten, with fresh godoc and comments.

- [x] 1.1 add-configvalue's httpserver 0.3.0 is merged and tagged. Run `git fetch`, branch `add-clientip` off `origin/main` (`~/.ai/tools/branch_from_origin.py add-clientip`), and move this change's directory onto it. Done when `git log -1` shows `origin/main`'s head, `cat http/httpserver/VERSION` reads 0.3.0, and `git ls-remote --tags origin http/httpserver/v0.3.0` lists the tag.
- [x] 1.2 In `http/httpserver`, require `github.com/realclientip/realclientip-go` v1.0.0. Done when `go mod tidy` keeps it, which it does once 2.1 imports it, and `go build ./...` passes.

## 2. The clientip package

- [x] 2.1 Create `http/httpserver/clientip/` per design Decisions 3, 5, 6, 7 and 9:
  - `clientip.go`: the package doc, `NewContext` and `FromRequest`;
  - `trusted.go`: `TrustedProxies`, with mapstructure keys and `Additional`'s `validate:"dive,ip|cidr"` tag;
  - `resolver.go`: `Resolver`, whose zero value resolves to the remote address, `New`, `(Resolver).ClientIP`, the ranges built inside `New` from literals, a copy of realclientip's `ranges.Cloudflare`, the remote-address check against the same ranges before the header is read, and the 20-entry cut of `X-Forwarded-For`;
  - `errors.go`: `ErrInvalidTrustedProxy`.

  Done when `go build ./...` passes and `golangci-lint run ./clientip/...` reports nothing.
- [x] 2.2 Table tests in `clientip/` for:
  - the spec's resolution scenarios through `Resolver.ClientIP`: a trusted chain, a forged header with nothing trusted, a forged header from an untrusted peer, Cloudflare behind a translating load balancer and an ingress, every entry trusted, no header, an unparseable entry, a header split across lines;
  - the peer check with an IPv6 remote address (`[2001:db8::1]:443`), trusted and untrusted;
  - the bound: 20 trusted after the client falls back, and 19 resolves the client;
  - the zero `Resolver`, `New` with nothing set, and each switch on its own (Cloudflare, loopback, link-local, private), each matching its ranges;
  - `New` rejecting a bad `Additional` entry with `ErrInvalidTrustedProxy`, naming the index;
  - changing realclientip's `ranges.Cloudflare` after `New` not affecting the resolver;
  - `FromRequest` on a request without the context (spec "A request built in a test"), and with it.

  Done when `go test -run 'Test' -v ./clientip/...` passes, every test runs and none is skipped.

## 3. httpserver wiring

- [x] 3.1 Add `TrustedProxies clientip.TrustedProxies` with `mapstructure:"trusted_proxies"` to `Config`, and update `Config`'s godoc and `Validate`'s doc so they say the tags check `trusted_proxies`. Done when the package builds.
- [x] 3.2 The Provider calls `clientip.New(cfg.TrustedProxies)` after validation, wraps the error as it wraps tlsconfig's, and stores the `Resolver` on the `Server`. `Server.httpServer` builds its base context with `clientip.NewContext` (design Decision 2), and the doc on the Provider and on `Serve` says so. Done when the package builds.
- [x] 3.3 Tests in `config_test.go`:
  - spec "Nothing trusted by default";
  - "A malformed additional entry" through configloader, naming `trusted_proxies.additional[1]`;
  - "Reported with the other field problems" (the port and `trusted_proxies.additional[0]` together).

  Done when `go test -run 'TestConfig' -v ./...` passes.
- [x] 3.4 Tests in `server_test.go`. A real listener always reports `127.0.0.1`, so the spec's scenarios go through the base-context seam instead: build the `*http.Server` with `export_test.go`'s `HTTPServer(ctx, s)`, attach `srv.BaseContext(nil)` to an `httptest.NewRequest` whose `RemoteAddr` is the spec's address (`req.WithContext(...)`, a Cloudflare address such as `172.68.1.1:443`), and call `srv.Handler.ServeHTTP`. This runs the real base context and middleware chain with the exact addresses the scenarios use:
  - "Behind a trusted proxy chain";
  - "Resolved from the outermost middleware", with middleware at the lowest order recording `FromRequest`;
  - "A handler that replaced the context";
  - "Two servers, two trust settings": both servers are built under fx with `ProvideServer` and injected by `NameTag`, then each goes through the same seam.

  Add one real-listener smoke test, with `loopback` trusted: a request to the bound address with `X-Forwarded-For: 203.0.113.7` resolves `203.0.113.7`. That proves `BaseContext` is wired into serving. Done when `go test -run 'TestServer|TestModule' -v ./...` passes, the new tests run and none is skipped.
- [x] 3.5 httpserver `README.md`:
  - a `trusted_proxies` section under Configuration, listing the keys and the ranges each covers, and saying the ingress that forwards to the server must be trusted too;
  - a `clientip` heading with its exported members, and usage examples for net/http middleware and Echo's `IPExtractor`;
  - a link to `docs/client-ip.md`'s preconditions.

  Done when each new export appears in the README.
- [x] 3.6 Write `docs/client-ip.md` per design's "Docs rollup":
  - resolved on demand from the context;
  - the remote address as the last hop, and why it's checked (Decision 9);
  - the 20-entry bound;
  - which proxies to trust: every hop that appends, plus the ingress, checked against a real header first; the `cloudflare` plus `private` recipe for Cloudflare in front of a load balancer that translates addresses, with the header it produces;
  - the Cloudflare preconditions, enforced at the edge when its address never reaches the header;
  - what `private` still trusts (every pod and node), and the narrower `additional` range or NetworkPolicy that tightens it.

  Nothing specific to one deployment, its address blocks included. Add a pointer section to `docs/http.md`, and mention client IP in httpserver's row in the root `README.md`. Done when the three files are updated and every link resolves.
- [x] 3.7 Bump `http/httpserver/VERSION` by a minor version (new exports, new dependency), above the released 0.3.0. Done when `VERSION` reads 0.4.0.
- [x] 3.8 Verify httpserver with the constitution's chain, run from `http/httpserver`: `modernize -fix ./...`, `golangci-lint run --fix ./...`, a re-run without `--fix` if files changed, `go test ./...`, then `govulncheck ./...` (with CI's pinned version). Done when every step passes with no new warnings.

## 4. httprouter

- [x] 4.1 Wait until the httpserver release from group 3 is published. Then, on a branch off `origin/main` that includes it, raise `http/httprouter`'s go.mod requirement on `http/httpserver` to it. Done when `GOWORK=off go build ./...` passes in `http/httprouter`.
- [x] 4.2 In `provider.go`, set `e.IPExtractor = clientip.FromRequest` (design Decision 8), and update the Provider doc's `c.RealIP()` sentence. Done when the package builds.
- [x] 4.3 Tests in `provider_test.go` and `server_test.go`. httpserver's `HTTPServer` helper lives in its `export_test.go`, so httprouter's tests can't see it. Instead they hand the router the context httpserver's base context would carry, built from httpserver's exported API: `clientip.New(clientip.TrustedProxies{Cloudflare: true})`, then `clientip.NewContext` on the request, then the router's `ServeHTTP`. httpserver's own tests (3.4) prove a served request gets that context, so the two together cover the scenario.
  - spec "A forged forwarding header" (kept), with a resolver that trusts nothing, attached through `clientip.NewContext`;
  - "A router served outside httpserver" (the existing net/http test server case, with no resolver on the context);
  - "Behind a trusted proxy", through the `clientip.NewContext` seam, with `RemoteAddr` `172.68.1.1:443` and `X-Forwarded-For: 6.6.6.6, 203.0.113.7`, expecting `c.RealIP()` to be `203.0.113.7`;
  - one fx smoke test through `ProvideServer` and `httpserver.ProvideRunner` on a real listener, with `loopback` trusted: `X-Forwarded-For: 203.0.113.7` reaches the handler as `c.RealIP()`. That proves the extractor is wired end to end.

  Done when `go test -run 'RealIP|ClientIP' -v ./...` passes and the new tests run.
- [x] 4.4 httprouter `README.md`: the `c.RealIP()` line says it follows the server's `trusted_proxies`, with a link to httpserver's section. Done when the README is updated.
- [x] 4.5 Bump `http/httprouter/VERSION` by a minor version (go.mod raises a sibling's minor). Done when `VERSION` reads 0.2.0.
- [x] 4.6 Verify httprouter with the constitution's chain, run from `http/httprouter`: `modernize -fix ./...`, `golangci-lint run --fix ./...`, a re-run without `--fix` if files changed, `go test ./...`, then `govulncheck ./...`. Done when every step passes with no new warnings.

## 5. Across modules

- [x] 5.1 Run `go test -short ./...` in every module in `go.work` (`go list -m -f '{{.Dir}}' | while IFS= read -r mod; do (cd "$mod" && go test -short ./...); done`). If any module fails, fix it and re-run 3.8 and 4.6 until it passes. Done when every module passes.

## Workflow follow-up

- httpserver (groups 1 to 3) and httprouter (group 4) ship as separate pull requests, in that order, as design's Migration Plan says.
- Archive once both have merged, recording any deviations in design.md.
