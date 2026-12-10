# Proposal

## Why

`lock.Local`, the connector behind mode `local`, keeps leases in a hand-rolled mutex and map and scans every lease for
expiry on each acquire. Expiring, concurrent in-memory maps are a solved problem with maintained libraries, and the
repo's rule is to use one rather than hand-roll it. otter is also the library the planned cache module will build on,
so taking it now gives both one dependency to learn and keep current.

## What Changes

- `lock.Local` keeps its leases in an unbounded `github.com/maypok86/otter/v2` cache with a per-entry expiry of each
  lease's TTL, in place of its mutex and map. Acquire, refresh and release each run as one `Compute` on the name's
  key, so each check-and-write stays atomic per name.
- Expiry moves from a scan of every lease on each acquire to otter's own expiry: an expired lease reads as absent at
  once and is cleared by a later acquire, with no background goroutine.
- Leases keep being judged on the monotonic clock, through a `Clock` handed to otter, so a wall-clock step can't end
  or extend a lease.
- `Local`'s zero value stays ready: the cache is built on first use. `Local.Close` still does nothing, so a `Local`
  reopened by another app keeps its leases.
- No exported API changes. Mode `local` keeps the whole store contract and keeps passing `locktest.Conformance`.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

None. The `lock` spec's "The local connector locks within one process" requirement is unchanged: only how `Local`
stores its leases changes. The change sets `skip_specs: true`.

## Impact

- `lock`: internals only. `Local`'s exported methods and its zero-value readiness are unchanged. Its go.mod gains
  `github.com/maypok86/otter/v2`, which requires only testify and a yaml module lock already has. The README row
  for `Local.Acquire` changes wording. `lock`'s VERSION takes a minor bump, since gorelease's floor demands one for
  an added requirement.
- No other module changes. `testing/locktest` and `redis/redislock` are untouched; locktest's `Fake` keeps its own
  map, since a test double carrying hold and fail state isn't a cache.
