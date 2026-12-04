# Proposal

## Why

The modules are to move from `github.com/sikhlana/pkg/...` to an import path on a domain Saif owns, `go.saifmahmud.name/pkg/...`, so the path outlives any one code host. The go command resolves such a path only through HTTPS on that host, answering `?go-get=1` with a `go-import` meta tag. The answer is fixed: one host, one repository, three responses. Nginx Proxy Manager, already on Saif's server, can serve it from a proxy host's config. This change defines that config and keeps a reviewed copy in the repo. Renaming the modules is a separate change once it's live.

## What Changes

- An Nginx Proxy Manager proxy host for `go.saifmahmud.name`, with a Let's Encrypt certificate and Force SSL. Its Advanced config answers every request itself, so its forward target is never used:
  - **go-get requests.** `/pkg` or any path below it, with `go-get=1` in the query, returns 200 HTML holding the `go-import` tag `go.saifmahmud.name/pkg git https://github.com/sikhlana/pkg` and nothing else; pkg.go.dev builds source links from it. That one prefix covers every module and package in the repository.
  - **Browsers.** The same paths without `go-get=1` redirect (302) to `https://pkg.go.dev/go.saifmahmud.name<path>`.
  - **Everything else** returns 404, except Let's Encrypt's HTTP-01 challenge path, which NPM keeps serving.
- `docs/vanity-imports.md`: why the import path is a vanity path, the Advanced config verbatim, the NPM setup steps, and the post-deploy checks. It's the source of truth NPM's copy is pasted from.
- Left out: a Go server, container or CI job (rejected, see design.md Decision 1), a `go-source` tag (design.md Decision 4), and renaming the modules.

## Capabilities

### New Capabilities

- `vanity-imports`: go-get responses mapping `go.saifmahmud.name/pkg` and every path below it to the repository's git URL; browser redirects to pkg.go.dev; 404 for anything outside `/pkg`; HTTPS only.

### Modified Capabilities

None.

## Impact

- **Library modules and tools:** none touched; no exported API changes. Nothing in `go.work` or CI changes.
- **New dependencies:** none.
- **Docs:** `docs/vanity-imports.md` (new).
- **Operations:** a DNS record for `go.saifmahmud.name` and an NPM proxy host on Saif's server, both set up by hand after merge (design.md Migration Plan).
- **Release:** nothing is published.
