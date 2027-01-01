# Tasks

One pull request. Nothing in the repo requires either module, so no task waits for a release.

Until task 3.7 rewrites `go.work`, it lists the two old directories and a plain `go test` fails on them. Use the make targets, which
run with `GOWORK` off.

## 1. tieredcache

- [x] 1.1 `git mv cache/cachetiered cache/tieredcache` and `cachetiered.go` to `tieredcache.go`, then replace the name throughout:
  the module path, the package, `fx.Module`'s name, the private group tag, `fxwiring.For`, `instrumentationName`, `Topic`'s value
  and godoc, error text, comments and tests. Done when `make -C cache/tieredcache test` passes and no
  `cachetiered` is left but in its README, which is 1.4's.
- [x] 1.2 Change the tests first, for design decision 3. `TestAHandBuiltStoreAppliesDropsNamingItsInstanceOrNone` becomes
  `TestAHandBuiltStoreAppliesOnlyDropsNamingItsInstance`: a drop naming another instance, none, or its own in capitals is ignored,
  and one naming its own lands. Send the ignored ones first, as it does now, so they've arrived once the last has landed. Delete
  `TestADropNamingNoInstanceReachesEveryLayer`. Done when
  `make -C cache/tieredcache test` fails on that first test alone, for the nameless and the capitalised drop.
- [x] 1.3 Compare instance names for equality in `relay.drop` and `relay.siblings`, and take the allowances for earlier versions out
  of the godoc of `drop`, `relay.drop`, `InstanceSettings.Under`, `Store.Subscriber`, `Store.OpenOver` and `Module`. Done when
  `make -C cache/tieredcache test` passes, and no comment in the module mentions an earlier version or ignoring case.
- [x] 1.4 `cache/tieredcache/README.md`: the title, every identifier, and `Topic`'s row. Take out the "Upgrading to 0.5.0" paragraph,
  which describes versions this path never had, and what the rows for InstanceSettings, Module, Store.OpenOver and
  Store.Subscriber and the Reads, writes and drops section say of nameless drops, case and earlier versions. Add to
  InstanceSettings' row that a store built by hand should set Under, or its drops reach only stores that leave it unset too. Done when
  `make -C cache/tieredcache lint` accepts the README.
- [x] 1.5 Set `cache/tieredcache/VERSION` to 0.1.0, its first version.

## 2. socks5dialer

- [x] 2.1 `git mv socks5/socks5dialer dialer/socks5dialer`, and replace the import path in go.mod and the tests. `socks5/` is gone
  with it. Done when `make -C dialer/socks5dialer test` passes and `git grep socks5/socks5dialer` finds it only in
  `openspec/changes/` and the files that 2.2 and groups 3 and 4 name.
- [x] 2.2 `dialer/socks5dialer/README.md`: the title, and the link to dialer's README in its overview. Done when
  `make -C dialer/socks5dialer lint` accepts the README.
- [x] 2.3 Leave `dialer/socks5dialer/VERSION` at 0.1.0, this path's first version.

## 3. The modules they serve, and the repo's index

- [x] 3.1 `cache/README.md`: name tieredcache where it names cachetiered. Done when `git grep cachetiered cache` finds nothing.
- [x] 3.2 Bump `cache`'s VERSION as a patch, 0.7.1 to 0.7.2.
- [x] 3.3 `dialer/README.md`: link `./socks5dialer/README.md`, under the name `dialer/socks5dialer`. Done when the link resolves.
- [x] 3.4 Bump `dialer`'s VERSION as a patch, 0.1.2 to 0.1.3.
- [x] 3.5 Root README: rename the row for `cache/cachetiered`, move the row for `socks5/socks5dialer` to follow `dialer`'s, and
  name tieredcache in the line on `docs/cache.md`. In the line on tags, say modules below the root, not nested modules. Done when the table is still in alphabetical order and its links resolve.
- [x] 3.6 `cmd/pkg/internal/docs/placement.go`: `tieredcache` in place of `cachetiered`. Extend the placement test with a case that
  rediscache and tieredcache give cache's text, as `TestPlacementOfADialersBackends` does for dialer's. Done when
  `make -C cmd/pkg test` passes.
- [x] 3.7 `make gowork`, which rewrites `go.work` and `cmd/pkg`'s baked index. Done when `make check-generated` passes and the diff
  of both holds only the two modules' entries.
- [x] 3.8 Bump `cmd/pkg`'s VERSION as a patch, 0.1.11 to 0.1.12, or the next one if `main` has moved on.

## 4. Constitution, docs and specs

- [x] 4.1 `openspec/config.yaml`: the five edits in design decision 2, as worded there. Done when `openspec
  instructions tasks --change rename-nested-modules` gives the new wording in its context.
- [x] 4.2 `docs/layout.md`: a section on where a store or backend lives and how it's named, with the reasons from decisions 1 and 2, and without the
  old names. Done when the constitution's pointer to it leads to that section.
- [x] 4.3 `docs/cache.md`: the links, the section's title and the names. Take out the sentence on a drop naming no instance.
- [x] 4.4 `docs/dialer.md`: the link to socks5dialer's README, and its name. Done, for 4.3 too, when every relative link in both
  files resolves.
- [x] 4.5 Leave `openspec/specs/` to the archive, which retires cachetiered's spec (design decision 5). Done when
  `openspec_trial_archive.py rename-nested-modules --keep` passes and its copy's specs hold `tieredcache`, and no `cachetiered`
  under any of them. Delete the copy afterwards.

## 5. Verification

- [x] 5.1 Check both moves against `origin/main`, as design decision 6 says: export each old directory, apply the same replacement and
  file rename, and `diff -r` it with the new one. Done when every difference is on that decision's list.
- [x] 5.2 `git grep -nE 'cachetiered|socks5/socks5dialer' -- ':!openspec/changes' ':!openspec/specs'` finds nothing.
- [x] 5.3 Verify `cache/tieredcache`: `make fix`, `make lint`, `make test`, `make vulncheck`.
- [x] 5.4 Verify `dialer/socks5dialer` the same way.
- [x] 5.5 Verify `cache` the same way.
- [x] 5.6 Verify `dialer` the same way.
- [x] 5.7 Verify `cmd/pkg` the same way, then `make check-generated` and `make check-readmes` from the root.
- [x] 5.8 `make sweep` from the root. If it fails, fix it and repeat 5.3 to 5.8 until it passes.

## 6. Review round 1

design.md, "Review fixes", says what changed and why.

- [x] 6.1 Test that a tieredcache store built by hand with `Under` unset takes a drop naming no instance:
  `TestAHandBuiltStoreNamingNoInstanceAppliesDropsNamingNone`. Done when it passes, and fails with `relay.drop` changed to ignore
  nameless drops.
- [x] 6.2 Say in the godoc of `InstanceSettings.Under` that a store built by hand should set it, as the README does.
- [x] 6.3 Verify `cache/tieredcache` as in 5.3, then `make sweep`, `make check-generated` and `openspec validate --strict`.
- [x] 6.4 Root README: the rows for cache, tieredcache and rediscache say that the app declares the instances and sets a copy's
  lifetime, where they gave both to the operator. Done when they agree with each module's own README.

## Workflow follow-up

- Record in `design.md` what happened, then archive on the same branch before the pull request opens. `git grep cachetiered
  openspec/specs` then finds nothing.
- Run the release tool's `plan` and `check` against `origin/main` once the work is committed, before pushing.
