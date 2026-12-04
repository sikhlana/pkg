# Design

## Context

See proposal.md for why. `go.saifmahmud.name` is proxied through Cloudflare, which connects to the origin over HTTPS, caches the 200s on its edge for a day (`cache-control: max-age=86400` and `cf-cache-status: HIT`, under a zone-wide cache setting), and injects its Web Analytics beacon into HTML bodies (harmless: the go command stops reading at `<body>`, and browsers never get the 200). Saif's server runs Nginx Proxy Manager (NPM), which terminates TLS with Let's Encrypt certificates. An NPM proxy host is an nginx `server` block that NPM generates, and its Advanced tab pastes raw directives into that block. NPM generates its own `location /` (the proxy to the forward target) and a location for Let's Encrypt's HTTP-01 challenges. With Force SSL on, it adds server-level directives that redirect HTTP to HTTPS, exempting the challenge path.

## Goals / Non-Goals

**Goals:**
- Answer the go command and pkg.go.dev for `go.saifmahmud.name/pkg/...` with config on the proxy already running, and no new process, image or code.
- Keep the config in the repo, reviewed, so NPM's copy can be rebuilt.
- Check the config's logic locally before it reaches NPM.

**Non-Goals:**
- More repositories, or behaviour beyond fixed responses. If either is needed, revisit Decision 1.
- Automating NPM: the proxy host is set up by hand through its UI.
- Renaming the modules to the new path: a follow-up change once this is live.

## Decisions

### 1. NPM config, not a Go server

All of the behaviour is three fixed responses for one host and one repository. Server-level nginx directives in the proxy host's Advanced tab produce them before any location is chosen, so NPM's forward target is never contacted. It can point at anything, such as `127.0.0.1:1`.

- *Rejected: a plain net/http server in `tools/vanity`, with a Dockerfile, compose.yaml (built on the server) and a CI job.* That gives unit tests and room for logic, but it costs about 3 hours, a container to run and update, a repo checkout on the server, a CI job, a Dependabot entry and a constitution sentence, all for responses that never change. Saif chose the NPM route in review. The tool comes back if more repositories or real logic appear.
- *Rejected: a Caddy snippet.* The server runs NPM, not Caddy.

### 2. The Advanced config

`docs/vanity-imports.md` holds this verbatim; NPM's Advanced tab gets a paste of it:

```nginx
default_type text/html;

set $vanity "";
if ($request_uri ~ "^(?<vanity_path>/pkg(?:/[^?]*)?)(?:\?.*)?$") {
    set $vanity "pkg";
}
if ($args ~ "(^|&)go-get=1(&|$)") {
    set $vanity "${vanity}+go-get";
}

if ($vanity = "pkg+go-get") {
    return 200 '<!DOCTYPE html><html><head><meta name="go-import" content="go.saifmahmud.name/pkg git https://github.com/sikhlana/pkg"></head><body></body></html>';
}
if ($vanity = "pkg") {
    return 302 https://pkg.go.dev/go.saifmahmud.name$vanity_path;
}
if ($uri !~ "^/\.well-known/acme-challenge/") {
    return 404;
}
```

- *Rejected: `$uri`, for the match or the redirect.* `$uri` is percent-decoded and normalised, so `return 302 ...$uri` put `/pkg/%0d%0aSet-Cookie:%20x=1` into the Location header as a raw CR/LF. That splits the response: the live host returned a separate `set-cookie: x=1` header, and sent `/pkg/a%20b` on with a raw space (`.scratch/2026-12-03-vanity/findings/01-uri-response-splitting.md`). gixy's `http_splitting` check flags the same pattern. `$request_uri` is the request target exactly as sent, still percent-encoded, and a raw CR/LF can't appear in it. The match and the redirect both read it, so what decides "under `/pkg`" is the same string that goes into Location. The path comes out through a named capture, `(?<vanity_path>...)`, which becomes a variable when the regex matches and isn't overwritten by the later `$args` regex.
- *Rejected: `set $vanity_path $1`.* nginx percent-escapes a numbered capture copied by `set` when the request URI contains `%`, so `/pkg/a%20b` redirected to `.../pkg/a%2520b`. That happened live after the first fix and again on stock `nginx:1`. A named capture is read straight from the matched string, unescaped: `.scratch/2026-12-03-vanity/runs/*-nginx1-capture-escaping.txt`. `$args` is the query part of that same request target, also undecoded.
- A raw `/pkg/../x` now matches and redirects to `https://pkg.go.dev/go.saifmahmud.name/pkg/../x`. That's accepted: the target is always pkg.go.dev, so it can't become an open redirect, and the go command never sends dot segments.
- nginx has no `&&` in `if`, so the two conditions combine through `$vanity`, the same pattern NPM's own force-ssl include uses.
- *Rejected: `$arg_go-get`.* nginx variable names stop at `-`, so it parses as `$arg_go` followed by the text `-get`. Matching `$args` is the only way to test a hyphenated parameter. The anchored regex also rejects `go-get=10` and `xgo-get=1`.
- The 404 exempts `/.well-known/acme-challenge/`, so NPM's challenge location still answers and the certificate renews over HTTP-01. That test reads `$uri` on purpose: it must agree with NPM's location matching, which uses the normalised path, and it writes nothing into a header. Every other path outside `/pkg` gets 404 before NPM's `location /` would proxy it.
- `default_type text/html` sets the 200's `Content-Type` (it's allowed at server level, unlike inside `if`).
- The import prefix and the redirect host are literals, so the request's `Host` can't change them.
- At the origin, plain HTTP never reaches this config. NPM's `backend/templates/proxy_host.conf` (NginxProxyManager/nginx-proxy-manager, `develop`) includes `_forced_ssl.conf` before `{{ advanced_config }}`, both at server level, and server-level rewrite directives run in file order. So with Force SSL on, NPM's own `return 301 https://$host$request_uri` answers HTTP requests first. Cloudflare sits in front, though, and talks to NPM over HTTPS, so a client's plain-HTTP request arrives at NPM as HTTPS and is answered with the 200 (`runs/*-live-plain-http.txt`). The redirect to HTTPS has to come from Cloudflare: its "Always Use HTTPS" setting, or a redirect rule for `go.saifmahmud.name`.

### 3. One go-import prefix for the repository

`/pkg` and every path below it answer with prefix `go.saifmahmud.name/pkg`, the repository root. The go command finds each module in the subdirectory its path names and matches tags `<dir>/v<version>`, which is the repo's existing layout, so the config never lists modules.

- *Rejected: one prefix per module*, through the go-import subdirectory field. It needs a module list in the config and newer go commands.

### 4. No go-source tag

The 200 carries only the `go-import` tag. pkg.go.dev builds source links itself: pkgsite's `internal/source/source.go` (`moduleInfoDynamic`) first matches the go-import repository URL against known hosts, and for `github.com` it uses its own version-aware GitHub templates and ignores whatever a `go-source` tag says.

- *Rejected: a `go-source` tag with templates on `main`.* It was live briefly on 2026-12-03, because Saif asked for it once the response was seen without one. pkgsite ignores it for a GitHub repository, so it changed nothing there. Any other tool that reads it would get links pinned to `main`, showing current code on older versions. Saif chose to remove it in review.
- Check after the rename: once modules declare `go.saifmahmud.name/pkg/...` and a version is published, open a package on pkg.go.dev. Add a tag only if source links are missing (tasks.md, Workflow follow-up).

### 5. 302, not 301

Browsers cache a 301 indefinitely, which would make a later change of target sticky.

### 6. Checked locally in a throwaway nginx

Before NPM, the config runs in `nginx:1` (`docker run --rm`), inside a server block shaped like NPM's: the snippet at server level, then a `location /` returning 418 and an acme location returning 204. curl checks every scenario of the spec that doesn't need TLS or DNS. A 418 anywhere means the snippet let a request reach `location /`. The harness lives in `.scratch/` and extracts the snippet from `docs/vanity-imports.md`, so the doc is what gets tested. HTTPS, the redirect from HTTP and the go command are checked after deploy.

## Risks / Trade-offs

- [No unit tests] → The local nginx run checks the logic, and the post-deploy checks cover what it can't.
- [NPM's database holds the live copy] → `docs/vanity-imports.md` is the source of truth, and the docs page says to paste from it. Rebuilding the host takes a minute.
- [The vanity host goes down] → New fetches of uncached versions fail, but proxy.golang.org caches every version it has served.
- [The module rename depends on this being live] → The Migration Plan deploys and verifies before the rename starts.

## Migration Plan

Operator steps after merge, outside the branch:
1. DNS: point `go.saifmahmud.name` (A, and AAAA if the server has IPv6) at the server, proxied through Cloudflare, with "Always Use HTTPS" on (or a redirect rule for the hostname). The zone's cache rule stays: Saif chose to keep edge caching over bypassing it for this host. The cost is that cached answers outlive a config change by up to a day: a plain-HTTP 200 cached before "Always Use HTTPS" went on kept being served until a purge (`.scratch/2026-12-03-vanity/runs/*-live-cache-status.txt`, then `*-live-after-purge.txt`).
2. NPM: add a proxy host for `go.saifmahmud.name`, forward target `127.0.0.1:1` (never contacted), SSL tab with a Let's Encrypt certificate and Force SSL on, and the Advanced tab holding the config from `docs/vanity-imports.md`.
3. Verify by hand after deploy (these can't run before DNS and TLS exist):
   - `curl -s 'https://go.saifmahmud.name/pkg/kernel?go-get=1'` shows the go-import tag and no go-source tag.
   - `curl -sI https://go.saifmahmud.name/pkg/kernel` shows a 302 to pkg.go.dev.
   - `curl -sI 'http://go.saifmahmud.name/pkg?go-get=1'` gets Cloudflare's 301 to the same URL on HTTPS. Without Cloudflare in front it would be NPM's 301, per the include order in Decision 2.
   - `curl -sS -o /dev/null -D - 'https://go.saifmahmud.name/pkg/%0d%0aSet-Cookie:%20x=1' | cat -v` shows one Location header with `%0d%0a` still encoded, and no `set-cookie: x=1`.
   - `curl -sI https://go.saifmahmud.name/other` is a 404.
   - `GOPROXY=direct GONOSUMDB=go.saifmahmud.name go mod download -json go.saifmahmud.name/pkg/kernel@v0.4.0` fails with "module declares its path as github.com/sikhlana/pkg/kernel". That error proves the go command followed the tag to `github.com/sikhlana/pkg` until the rename lands. `GONOSUMDB` keeps sum.golang.org out of it, so its lookup can't report a different error first.
4. After any config change, and after turning on "Always Use HTTPS", purge Cloudflare's cache for the hostname, or old answers keep being served for up to a day.
5. Rollback: delete or disable the proxy host. Nothing depends on it until the rename.

## Implementation Notes

- No deviations from the plan. `docs/vanity-imports.md` carries the Decision 2 config byte-identical to this file's.
- The local check (Decision 6) passed all 15 non-TLS spec cases on `nginx:1` on 2026-12-04, with no request reaching `location /`. A negative control with the 404 guard removed failed 4 cases with 418, so the harness catches a broken config. Evidence: `.scratch/2026-12-03-vanity/findings/06-doc-config-passes-locally.md`.
- Open follow-ups: the Migration Plan's operator steps after merge, then a separate change renaming the modules to `go.saifmahmud.name/pkg/...`, then the pkg.go.dev source-link check from Decision 4.
