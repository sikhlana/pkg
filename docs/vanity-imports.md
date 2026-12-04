# Vanity imports

The modules' import path is to be `go.saifmahmud.name/pkg/...` rather than `github.com/sikhlana/pkg/...`, so the path outlives any one code host. The go command resolves a path on a custom domain over HTTPS: it requests the path with `?go-get=1` and reads a `go-import` meta tag naming the repository behind it. This page says how `go.saifmahmud.name` answers, why it's shaped that way, and how to rebuild it. The full discussion, including the alternatives rejected, is in the add-vanity change's design.md under [openspec/changes](../openspec/changes); the behaviour is specced in [openspec/specs/vanity-imports](../openspec/specs/vanity-imports/spec.md).

## Proxy config, not a server

The whole job is three fixed answers for one host and one repository: the go-import tag for go-get requests, a redirect to pkg.go.dev for browsers, and 404 for anything else. Nginx Proxy Manager (NPM), already on the server, can give them from a proxy host's Advanced tab, whose directives run at server level before any location is chosen. So there's no process, image, CI job or dependency to keep up.

A small Go server with unit tests was turned down: a container, a checkout on the server and a CI job, all for responses that never change. It comes back if a second repository or real logic is needed.

## One prefix for the repository

`/pkg` and every path below it answer with the prefix `go.saifmahmud.name/pkg`, the repository root. The go command finds each module in the subdirectory its path names and matches tags `<dir>/v<version>`, which is how the repo is already laid out and released, so the config never lists modules and a new module needs no change here. One prefix per module, through go-import's subdirectory field, would need a module list in the config and a newer go command.

## No go-source tag

The 200 carries the go-import tag and nothing else. pkg.go.dev builds source links itself: for a repository on `github.com` it uses its own version-aware templates and ignores any `go-source` tag. A tag would only reach other tools, and with templates on `main` it would show them current code for older versions. If source links on pkg.go.dev turn out to be missing once the modules carry the new path, that's the time to add one.

## 302, not 301

Browsers cache a 301 indefinitely, which would make a later change of target sticky.

## The Advanced config

This is the source of truth: NPM's Advanced tab holds a paste of it, and a change goes here first.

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

Why it reads the way it does:

- **The path comes from `$request_uri`, not `$uri`.** `$uri` is percent-decoded, so redirecting to it put `/pkg/%0d%0aSet-Cookie:%20x=1` into the Location header as a raw CR/LF, which split the response and added a `Set-Cookie` header. `$request_uri` is the request target as sent, still encoded, so a raw CR/LF can't appear in it. The match and the redirect read the same string, so what decides "under `/pkg`" is what goes into Location.
- **The path is a named capture.** Copying a numbered capture with `set $x $1` makes nginx percent-escape it when the URI holds `%`, so `/pkg/a%20b` redirected to `.../a%2520b`. A named capture is read straight from the matched string and isn't overwritten by the later `$args` match.
- **`go-get` is matched in `$args`.** nginx variable names stop at `-`, so `$arg_go-get` parses as `$arg_go` followed by `-get`. The anchored regex also rejects `go-get=10` and `xgo-get=1`.
- **`$vanity` combines the two conditions**, because nginx's `if` has no `&&`. NPM's own Force SSL include uses the same pattern.
- **The challenge path is let through the 404**, so NPM's Let's Encrypt location still answers and the certificate renews. That test reads `$uri` on purpose: it has to agree with NPM's location matching, which uses the normalised path, and it writes nothing into a header.
- **The prefix and redirect host are literals**, so a request's `Host` header can't change them.
- **A dot segment such as `/pkg/../x` redirects as sent.** The target is always pkg.go.dev, so it can't become an open redirect, and the go command never sends one.
- **`default_type text/html`** sets the 200's Content-Type; it's allowed at server level, not inside `if`.

## Setting it up

1. DNS: point `go.saifmahmud.name` (A, and AAAA if the server has IPv6) at the server, proxied through Cloudflare, with "Always Use HTTPS" on or a redirect rule for the hostname. Cloudflare talks to NPM over HTTPS, so NPM's Force SSL never sees a client's plain-HTTP request; the redirect to HTTPS has to come from Cloudflare.
2. NPM: add a proxy host for `go.saifmahmud.name` with forward target `127.0.0.1:1`, which is never contacted because the config answers every request. On the SSL tab, request a Let's Encrypt certificate and turn Force SSL on. Paste the config above into the Advanced tab.
3. Cloudflare caches the 200s on its edge for a day under the zone's cache rule, which stays. After any config change, and after turning on "Always Use HTTPS", purge Cloudflare's cache for the hostname, or old answers keep being served.
4. Rollback: disable or delete the proxy host.

## Checking it after deploy

These need DNS and TLS, so they run against the live host:

1. `curl -s 'https://go.saifmahmud.name/pkg/kernel?go-get=1'` shows the go-import tag and no go-source tag.
2. `curl -sI https://go.saifmahmud.name/pkg/kernel` is a 302 to `https://pkg.go.dev/go.saifmahmud.name/pkg/kernel`, and `curl -sI https://go.saifmahmud.name/other` is a 404.
3. `curl -sI 'http://go.saifmahmud.name/pkg?go-get=1'` is Cloudflare's 301 to the same URL on HTTPS.
4. `curl -sS -o /dev/null -D - 'https://go.saifmahmud.name/pkg/%0d%0aSet-Cookie:%20x=1' | cat -v` shows one Location header with `%0d%0a` still encoded, and no `set-cookie: x=1`.
5. `GOPROXY=direct GONOSUMDB=go.saifmahmud.name go mod download -json go.saifmahmud.name/pkg/kernel@v0.4.0` fails with "module declares its path as github.com/sikhlana/pkg/kernel" until the modules are renamed. That error proves the go command followed the tag to the repository. `GONOSUMDB` keeps sum.golang.org's lookup from reporting a different error first.
