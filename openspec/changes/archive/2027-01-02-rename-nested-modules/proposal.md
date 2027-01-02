# Proposal

## Why

`socks5/` exists for one module, `socks5dialer`, which builds on no client here and serves only `dialer`. `cache/cachetiered` has
the right place and a name that reads backwards beside `rediscache`, `sshdialer` and `socks5dialer`. The constitution's rule for a
nested module asks for that backwards name, and was met for socks5dialer by making a group for it. pkg.go.dev knows no importer of
either module, and no running service uses cachetiered, so moving them is cheap now.

## What Changes

- **BREAKING** `socks5/socks5dialer` moves to `dialer/socks5dialer`. Its package name, exports, config and behaviour stay.
- **BREAKING** `cache/cachetiered` becomes `cache/tieredcache`, package name included. Its exports keep their names, and operator
  config doesn't change: the store is still `tiered`, and so is its section.
- **BREAKING** tieredcache's broadcast topic is `tieredcache`, where cachetiered's was `cachetiered`. Replicas running one don't
  hear the other's drops.
- tieredcache leaves out what cachetiered kept for replicas older than 0.5.0, none of which can send on the new topic: a drop
  naming no instance reaching every layer, and a drop's instance matching whatever its case.
- The constitution says where a backend lives and what it's called:
  - a module nested in another is `<module>/<name><module>`, `<name>` being its name in operator config;
  - a backend or store built on a client module here lives in that client's group instead;
  - a group is never made for one backend alone.
- Out of scope: where `add-filesystem` puts its SFTP driver, which that change decides under the new rule.

## Capabilities

### New Capabilities

- `tieredcache`: a bounded in-process copy in front of another cache store, kept in step across replicas. It takes over
  `cachetiered`'s requirements but for two differences: a drop that names no instance reaches no store that names one, and a
  drop's instance has to match exactly.

### Modified Capabilities

- `cachetiered`: retired, every requirement removed, since `tieredcache` takes its place.
- `cache`: one scenario names tieredcache where it named cachetiered. The behaviour doesn't change.

`socks5dialer`'s spec is named for the package, so it doesn't change.

## Impact

New module paths, each starting at 0.1.0, since versions belong to a directory:

- `cache/tieredcache`: a store with a `Module`, a `Config` and no runner, as cachetiered is. Its exported API is cachetiered's
  0.5.1, with `Topic`'s value changed.
- `dialer/socks5dialer`: a backend with a `Module`, a `Config` and no runner. Its exported API is socks5/socks5dialer's 0.1.0.

Removed modules, whose releases stay on the module proxy:

- `cache/cachetiered`, last released at 0.5.1;
- `socks5/socks5dialer`, last released at 0.1.0.

Docs or internals only, with no change to an exported API, a patch each:

- `cache` and `dialer`: their READMEs name or link the moved modules;
- `cmd/pkg`: its generated module index, and the package name its placement recipes go by.

`go.work`, the root README's rows, `docs/cache.md`, `docs/dialer.md` and `docs/layout.md` follow. There are no new dependencies.
