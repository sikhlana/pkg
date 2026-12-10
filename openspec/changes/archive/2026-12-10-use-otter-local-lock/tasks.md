# Tasks

One pull request touching `lock` only, branched from `origin/main` after `lock/v0.1.2` is published (design Migration
Plan). No mocked interface changes.

## 1. lock: Local on otter

- [x] 1.1 Add `github.com/maypok86/otter/v2` to `lock`'s go.mod at its latest release. Done when `go build ./...`
  passes and `go mod tidy -diff` is clean.
- [x] 1.2 Rewrite `local.go`: `Local` holds a `sync.Once` and an unbounded otter cache of `{owner, ttl}` leases with an
  `ExpiryWritingFunc` returning each lease's TTL and the monotonic `Clock` of design Decision 3; Acquire, Refresh and
  Release are one `Compute` each (Decision 2); `Close` stays a no-op (Decision 4). Keep the godoc's promises (zero
  value ready, safe for concurrent use, a reopened `Local` keeps its leases) and drop the per-acquire scan. Rewrite
  `export_test.go`'s helpers for the cache: `Leases()` returns the cache's `EstimatedSize()` after `CleanUp()`, and
  `Block(name)` holds the name's bucket lock by running a `Compute` on it in a goroutine that waits on a channel,
  returning only after a "started" signal sent from inside that `Compute`, so the lock is held when it returns (the
  test's `l.Block()` becomes `l.Block("job")`). Done
  when `local_test.go`'s contract tests pass, including `TestLocalExpiredLeaseTaken`,
  `TestLocalRefreshNeverRetakesExpiredLease`, `TestLocalStaleReleaseLeavesNewOwner`, the reacquire-resets-TTL test
  and `TestLocalJudgesExpiryAfterWaitingForItsLock`.
- [x] 1.3 Replace `TestLocalPrunesExpiredLeases` with a test that clean-up removes expired names: acquire three short
  leases, then poll with `require.Eventually` until `Leases()` is 0, within 3 seconds (otter's timer wheel clears an
  expired entry only once its roughly one-second slot has passed). Test that leases taken before `Close` still exclude
  and still expire after it. Done when both run and pass.
- [x] 1.4 Run locktest's conformance tests against the new `Local` in workspace mode, from `testing/locktest`
  (`go test -run Conformance -v ./...`, with the committed go.work pointing at the working-tree lock):
  `TestConformanceLocal`, the slow-connector, laggy-connector and shared-store runs. Done when every case passes;
  quote the output in the review.
- [x] 1.5 Update `lock/README.md`'s Exported Members row for `Local.Acquire` (no scan), and the "Local mode" section
  if it mentions how expiry works.
- [x] 1.6 Bump `lock`'s VERSION as a minor (0.1.2 to 0.2.0), since gorelease's floor demands one for an added
  requirement.

## 2. Verification

- [x] 2.1 On `lock`: `make fix`, `make lint`, `make test` (race detector) and `make vulncheck`, repeating until all
  pass.
- [x] 2.2 `make sweep` across every module in `go.work`. If it fails, fix and repeat 2.1 and 2.2 until both pass.

## 3. Review fixes, round 1

- [x] 3.1 A TTL that isn't positive expires a lease at once: the expiry calculator returns at least one nanosecond.
  Done when `TestLocalNonPositiveTTLExpiresAtOnce` covers acquire and refresh, failing before the fix and passing
  after.
- [x] 3.2 `Local` runs nothing in the background: the clock's `Tick` returns nil and `Acquire` runs `CleanUp()` before
  its `Compute`. Done when `TestLocalLeavesNoGoroutine` fails with ticks and passes without, and
  `TestLocalAcquireClearsExpiredNames` fails without the acquire-time clean-up and passes with it.
- [x] 3.3 The clean-up test counts only after waiting out its short leases, and `Leases()` no longer runs a clean-up.
  This replaces 1.2's wording for `Leases()` and 1.3's: the test waits until `Leases()` is 1, the probe it acquires
  through, not 0.
- [x] 3.4 The `Local` godoc and README row say expired names are cleared by later acquires; design Decisions 3 and 4
  and the Risks line match, with the fixes recorded under Review fixes.
- [x] 3.5 Re-run 1.4 and 2.1 to 2.2.

## 4. Review fixes, round 2

- [x] 4.1 Acquire and refresh with a TTL that isn't positive return `InvalidateOp` once the owner check passes, and the
  expiry calculator returns the TTL as is.
- [x] 4.2 The cache runs its tasks on the caller (`Executor: func(fn func()) { fn() }`).
- [x] 4.3 `Block` takes `*testing.T` and releases the bucket lock in `t.Cleanup`, at most once.
- [x] 4.4 design.md's Migration Plan, Risks line and Review fixes, and proposal.md's two clean-up lines, match the code.
- [x] 4.5 Re-run 1.4 and 2.1 to 2.2.
