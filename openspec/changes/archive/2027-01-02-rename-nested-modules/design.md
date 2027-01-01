# Design

## Context

Two modules implement another module's store or backend without building on a client from this repo: `cachetiered` layers memory
over another cache instance, and `socks5dialer` uses `golang.org/x/net`. Neither can be a package of the module it serves, whose
own conformance suite its tests run: `testing/cachetest` needs `cache`, and `testing/dialertest` needs `dialer`. cachetiered
also needs `broadcast`, which `cache` shouldn't carry.

The constitution puts such a module at `<module>/<module><name>`, and says a backend's group comes first "when there is one".
socks5dialer got a group made for it, so that sentence held, and nothing said it shouldn't have.

Nothing in the repo requires either module, so there's no dependency order to follow.

## Goals / Non-Goals

**Goals:**

- One rule says where every store and backend lives and what it's called, and every one follows it.
- Operator config stays as it is.

**Non-Goals:**

- Renaming packages inside a module, such as `telemetry/trace`. They're named for their role, not by this rule.
- Choosing `add-filesystem`'s path for its SFTP driver. It plans `sftp/sftpfilesystem`, built on `sshclient`, so the new rule
  reaches it. That change settles it.
- Renaming an export of either module, or fixing anything else in them.
- Rewriting archived changes, which keep the history as it was.

## Decisions

### 1. A backend is named for what operator config calls it, then the module it serves

| operator config | module | package | lives in |
|---|---|---|---|
| `store: redis` | cache | rediscache | `redis/` |
| `mode: redis` | lock | redislock | `redis/` |
| `mode: redis` | broadcast | redisbroadcast | `redis/` |
| `mode: http` | broadcast | httpbroadcast | `http/` |
| `mode: amqp` | queue | amqpqueue | `amqp/` |
| `mode: ssh` | dialer | sshdialer | `ssh/` |
| `mode: socks5` | dialer | socks5dialer | `dialer/`, from `socks5/` |
| `tiered` | cache | tieredcache | `cache/`, was cachetiered |

Every backend in a client's group already reads this way, because the group's name is the operator's word. The rule for a nested
module was the other way round, and cachetiered its only case. Turning that one round leaves a single order to remember.

Keeping `<module><name>` and renaming socks5dialer to `dialersocks5` was the alternative. It would have set it apart from
`sshdialer`, which apps list beside it. Allowing both orders, one for layers and one for backends, would have needed a judgment on
each new module.

### 2. It lives with the client it builds on, or else with the module it serves

A backend built on a client module takes that client's `Config` into its own section, and changes when the client does, so it
sits beside it. One with no client here has only the module it serves to sit with. A group is for a client and what builds on
it, or for a family of modules such as `http`, and a directory made for one backend says nothing its package name doesn't.

The constitution's Module layout section changes in three bullets. The one on nested modules keeps all but its first sentence,
which becomes:

```yaml
  - A module in a group lives at <group>/<group><name>
    (config/configloader, http/httpserver). Every library module's
    package name equals its directory name.
```

The next one says that a group directory may itself be a module. `cache` and `dialer` would then be groups too, and
`<group>/<group><name>` would ask for the old order again. So a module's directory stops counting as a group:

```yaml
  - A module's directory isn't a group, whether it holds packages
    (telemetry) or nested modules (cache). Packages inside a module
    are named for their role (telemetry/trace,
    telemetry/trace/otlpgrpc), not <group><name>. Such a package
    takes its repo path as its fx.Module name and tag prefix, and
    shares its module's spec and commit scope.
```

That also keeps the bullet on test doubles true as it stands: they're still the one exception to `<group>/<group><name>`, since a
nested module isn't in a group. The bullet on module directories becomes:

```yaml
  - A module directory holds packages, not modules, with one
    exception: code that can't join the module, because its tests run
    the module's own consumer-facing double or it would pull a
    sibling's dependencies into the module, is a nested module at
    <module>/<name><module>, where <name> is what operator config
    calls it (cache/tieredcache, dialer/socks5dialer). One built on a
    client module here lives in that client's group instead
    (redis/rediscache, ssh/sshdialer), and none gets a group made for
    it alone. docs/layout.md says why.
```

It says "one" rather than "a store or backend" because a module may have another word for its pluggable part, as
`add-filesystem` calls its own drivers.

Two lines elsewhere follow. The example `cachetiered.ProvideInstance`, under Config vs developer-time wiring, becomes
`tieredcache.ProvideInstance`. Under Versioning and releases, "nested modules keep their path (http/httpserver/v0.2.0)" becomes
"modules below the root keep their path", since a nested module is now one inside another. The root README's line on tags says it
the same way.

### 3. tieredcache starts on a topic of its own, without cachetiered's allowances

`Topic` is a constant that replicas of one service share, so its value is part of what they send each other. Keeping
`cachetiered` would let a service move during a rolling deploy without losing a drop. It would also leave a name nothing else
uses in the code for good. No running service uses the module, and a service that did would see what a lost drop already costs: a
copy stale for no longer than `MaxTTL`, 30 seconds by default.

On a new topic nothing older than tieredcache can send a drop, so two allowances made for replicas before cachetiered 0.5.0 have
nothing left to allow for, and go:

- a drop naming no instance reached every layer;
- a drop's instance matched ignoring case, because cache once matched instance names that way. cache now matches them exactly.

`relay.drop` and `relay.siblings` then compare the two names for equality. A store built by hand can leave `Under` unset, which
cache never allows a declared instance, and its drops then name none. They used to reach every layer, and now reach only the
stores that leave it unset too. The README says to set it.

Everything else an operator sees stays: `store: tiered`, the `tiered` section, `cache.instance` on logs and metrics, and the
metric `cache.tiered.drop_failures`. The metric's instrumentation scope is the module path, so that follows the move.

### 4. The old paths are deleted, without a last release

A module can tell its importers that it moved, through a `Deprecated` comment in go.mod, but only in a release. That takes a pull
request of its own, merged before the one that deletes it. With no importers there's nobody to tell. The old releases stay on the
proxy, so a build that pins one goes on working.

The new paths start at 0.1.0. Tags belong to a directory, and the release check holds a path with no release to its first version.

### 5. Archiving retires cachetiered's spec

The change gives tieredcache a whole spec and removes every requirement of cachetiered's. `openspec archive` refuses to leave a
spec with no requirements unless the change's `.openspec.yaml` says `retire_capabilities: true`, and then deletes it. This change
sets that, so the archive records where the spec went. Until then `openspec/specs/` keeps the old names.

### 6. The move is checked, not trusted

Both are `git mv`, then a replacement of names. `docs/layout.md` asks for a mechanical check of a move, and this one has an easy
one: the same replacement over the old trees from `origin/main` has to give the new trees, but for a short list of differences.
Those are `VERSION`, decision 3's edits, the relative links and upgrade note in the READMEs, and the order of imports.

## Risks / Trade-offs

- [No module has been removed from this repo before] → The release tool tests for a deleted nested module, in `plan`. `plan` and
  `check` compare commits, so they run locally once the work is committed, before anything is pushed.
- [`add-filesystem` is under way and also changes `go.work`, the root README and `cmd/pkg`: its `VERSION`, its generated index, and
  the same `case` in `placement.go` and the end of `placement_test.go`] → Whichever merges second merges `main` in, resolves those
  two files by hand, runs `make gowork` again and takes the next `cmd/pkg` patch.
- [Old import paths still show on pkg.go.dev] → Accepted. Their pages say what they always did, and nobody imports them.
- [A service could upgrade from cachetiered to tieredcache in a rolling deploy] → Copies stay stale for up to `MaxTTL` while both
  run. The pull request's body says so.

## Migration Plan

1. One pull request holds the whole change, archived on the same branch. Its title carries `!`, since two import paths break, and
   its body names both moves and the new topic.
2. Before pushing, run the release tool's `plan` and `check` against `origin/main`. `plan` lists every module, since `go.work`
   changes. `check` should report on `cache`, `cache/tieredcache`, `cmd/pkg`, `dialer` and `dialer/socks5dialer`, and on neither
   old path.
3. Merging releases both new modules at 0.1.0. Check their tags with `git ls-remote` before asking the module proxy for them,
   since it remembers a miss for a while.
4. Going back is a revert with five new versions, since the release check refuses one already used. The two old modules continue
   above their last releases, as restored ones do, and `cache`, `dialer` and `cmd/pkg` take their next patch.

Decisions 1 and 2 are for `docs/layout.md`, which the change updates itself.

## Review fixes

Round 1 of the implementation review, 2027-01-02. Neither changed behaviour.

1. **Nothing tested that a store naming no instance takes a drop naming none** (Decision 3). The spec asks for it, and the suite
   still passed with `relay.drop` changed to ignore every nameless drop. Test:
   `TestAHandBuiltStoreNamingNoInstanceAppliesDropsNamingNone`, which fails with that change.
2. **The godoc of `InstanceSettings.Under` said only that an unset one fails startup** (Decision 3). That holds for an instance a
   cache uses, while `New` accepts a store without one. The godoc now has the README's warning: a store built by hand should set
   it, or its drops reach only stores that leave it unset too.

## What happened

Built as planned, in one pull request, with no change to a decision. The comparison decision 6 asks for found only the differences
it lists.

- **Beyond the plan:** three rows of the root README said that the operator declares cache instances, and one that the operator
  sets how long tieredcache keeps a copy. Both are set in code, and have been since `cache` 0.6.0. The rows now say so.
- **Archiving:** it was the first here to retire a spec. Without `retire_capabilities`, `openspec archive` refuses, and with it
  deletes cachetiered's.

Left open: where `add-filesystem` puts its SFTP driver, which the new rule would put in `ssh/`.
