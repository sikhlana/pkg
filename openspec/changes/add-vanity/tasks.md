# Tasks

No library module or tool is touched, so there are no VERSION bumps, module READMEs, go.work entries, go generate runs or Go verification chains.

## 1. Config and docs

- [ ] 1.1 Write `docs/vanity-imports.md`: why the modules carry a vanity path and why it's NPM config rather than a server (design.md Decisions 1 and 3 to 5, as durable rationale); the Advanced config from Decision 2 verbatim, in one `nginx` code fence; the NPM proxy host settings and DNS from the Migration Plan; and the post-deploy checks. Verify it has no backticks in table cells, and that its config fence is byte-identical to design.md's
- [ ] 1.2 In `.scratch/<date>-vanity/`, write a harness that extracts the config fence from `docs/vanity-imports.md` into an NPM-shaped server block (Decision 6) and runs it in `docker run --rm` `nginx:1` on a localhost port. Verify with curl, saving output under `runs/`, that each case gets the spec's response: `/pkg?go-get=1` and `/pkg/http/httpserver?go-get=1` return 200 `text/html` with exactly one go-import tag and no go-source tag; `/pkg/log?x=1&go-get=1` returns the tag; `/pkg/log`, `/pkg/log?go-get=10` and `/pkg/http/httpserver` return 302 to the pkg.go.dev URL without the query; `/other/thing?go-get=1`, `/pkgs?go-get=1` and `/` return 404 with no tag; a `Host: evil.example` request returns the same tag; `/pkg/a%20b` returns 302 with `%20` intact in Location; `/pkg/%0d%0aSet-Cookie:%20x=1`, checked in raw headers (`curl -sS -o /dev/null -D - ... | cat -v`), returns one Location header with `%0d%0a` encoded and no Set-Cookie (the old `$uri` config and the `set $vanity_path $1` config were already run on `nginx:1` on 2026-12-03, in `.scratch/2026-12-03-vanity/runs/`: the first injects a Set-Cookie header, the second double-escapes `%`, so neither is retested); `/.well-known/acme-challenge/x` returns 204; and no case returns 418. Afterwards, list the pulled `nginx:1` image and ask before removing it
- [ ] 1.3 Run `openspec validate add-vanity --strict` and verify it passes

## Workflow follow-up

- Archive the change on this branch once every task is ticked, then open the pull request as a draft, titled `docs: add vanity import path config`.
- After merge, the Migration Plan's operator steps: DNS, the NPM proxy host, then the checks.
- Then a separate change to rename the modules to `go.saifmahmud.name/pkg/...`. Once it has published a version, open a package on pkg.go.dev and check that its source links reach GitHub at that version's tag; add a `go-source` tag only if they're missing (design.md Decision 4).
