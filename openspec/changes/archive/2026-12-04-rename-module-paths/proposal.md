# Proposal

## Why

The vanity host for `go.saifmahmud.name/pkg` is live (`vanity-imports`), and the release tool now accepts renamed modules (`release-ci`, archived as `2026-12-04-release-renamed-modules`). This change moves every module to that path, so the import path no longer depends on the code host.

## What Changes

- **BREAKING** for every consumer: each library module's path changes from `github.com/sikhlana/pkg/<dir>` to `go.saifmahmud.name/pkg/<dir>`, and consumers change their imports. Versions already published under the old path keep resolving through the proxy.
- **BREAKING** for cli's build-info flags: `-ldflags "-X github.com/sikhlana/pkg/cli.Version=..."` (and `.Revision`, `.Time`) becomes `-X go.saifmahmud.name/pkg/cli.Version=...`. The Go linker silently ignores an `-X` naming a symbol that doesn't exist, so a consumer who updates imports but not build flags ships binaries reporting the default version, with no error.
- Each module takes a minor VERSION bump, the constitution's pre-1.0 bump for a breaking change, so the version shows that imports must change. The release tool would accept a patch; the minor is a choice.
- `tools/release`'s own module path moves to `go.saifmahmud.name/pkg/tools/release`, which moves the repository path the path rule checks.
- The rename lands in four pull requests, one per dependency tier, leaf modules first, because lint, test and gorelease run with `GOWORK=off` and a go.mod can only require siblings already published at the new path:

| Tier | Modules | Waits for |
|------|---------|-----------|
| 1 | cli, config/configvalidator, config/configvalue, http/httpproblem, kernelrun, log, url/urlmask, and tools/release | nothing |
| 2 | config/configloader, http/httpnegotiation, http/httpvalidation, kernel, tls/tlsconfig | tier 1's releases |
| 3 | http/httpclient, http/httpserver, telemetry | tier 2's releases |
| 4 | http/httphealth, http/httprestclient, http/httprouter | tier 3's releases |

- Repo-wide references move with tier 1: the constitution's first line, the root README, `.golangci.yml` (its header and `goimports.local-prefixes`, which lists both prefixes until tier 4 drops the old one). `docs/vanity-imports.md` moves with tier 4, once its `go mod download` check can succeed.
- Left out: the `create-go-project` skill and the agent hub's notes, which live outside this repo, and the `publish-create-go-project` change; all three follow tier 4. No deprecation notice on the old path: the shared tags mean its `@latest` resolves to a renamed version, so a `Deprecated:` comment there would never be read.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

None. No spec states a module's import path; the constitution does ("A module's path is the repo path followed by its directory"), and that wording still holds once the repo path changes. The change sets `skip_specs`.

## Impact

- **Every library module** (18): its module path, so every consumer's import path, changes; its exported API is otherwise unchanged. Each also changes its sibling requirements and imports to the new paths, its README's Install line, and its VERSION (minor).
- **`http/httphealth`:** its OpenTelemetry instrumentation scope name (`instrumentation` in `checker.go`) moves to `go.saifmahmud.name/pkg/http/httphealth`, so anything filtering telemetry on the old scope stops matching. No spec or README states it.
- **`http/httpvalidation`:** its protobuf test fixture is regenerated for the new `go_package`; tests only.
- **`tools/release`:** internals only (module path and internal imports, plus regenerated mocks). Its behaviour is unchanged.
- **Repo files:** `openspec/config.yaml` (the repo line), `README.md`, `.golangci.yml`, `docs/vanity-imports.md`.
- **New dependencies:** none.
- **Release:** four pull requests, each publishing its tier's modules at the new path.
