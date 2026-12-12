# Design

## Context

The repo has no password hashing. cache's memory budget is the sibling for sizes in config: a plain `max_bytes`
integer, zero meaning `DefaultMaxBytes` through an unexported resolver. Laravel Go hashes with bcrypt at a configured
cost and offers `NeedsRehash`; a sibling codebase hashes with argon2id at fixed constants, embedding the parameters in
a PHC string and parsing it back with `Sscanf`, with no checks on what it parsed. `golang.org/x/crypto/argon2` panics
for zero iterations or lanes and for an empty key length. See proposal.md for why.

## Goals / Non-Goals

**Goals:**

- argon2id hashes whose cost the operator raises over time, with old hashes still verifying and flagged for rehashing.
- Bounded memory and time under bursts of sign-ins, whatever a stored hash says.

**Non-Goals:**

- bcrypt, scrypt or PBKDF2, hashing or verifying (Saif's call): no migration path from other schemes.
- Password policy (minimum length, breached-password checks): the app's validation.
- A pepper: a keyed hash on top would tie every hash to a key the operator must never lose; parked unless asked.
- A test double: tests configure small parameters.

## Decisions

### 1. argon2id through x/crypto, with a strict PHC codec of our own

`golang.org/x/crypto/argon2` derives the key. The PHC string, `$argon2id$v=19$m=<KiB>,t=<iterations>,p=<lanes>$<salt>$
<key>` with unpadded standard base64, is written and read by about fifty lines in the module: `strings.Cut` and
`strconv.ParseUint` over each field, refusing the leading zeros PHC forbids, strict base64 decoding that refuses
padding, CR and LF, and every field in the fixed order, nothing extra. `github.com/alexedwards/argon2id` was considered
and dropped (Saif's call): its v1.0.0 also parses with `fmt.Sscanf`, accepts zero iterations, zero lanes and empty keys
that make x/crypto panic, returns raw `fmt` and base64 errors, and its fixes since 2023 are unreleased, so it would hand
over a lax parse to validate again. The salt is 16 random bytes from `crypto/rand` and the key 32 bytes, both fixed.

### 2. Every stored field checked before deriving

`Verify` decodes the hash, then refuses it with `ErrInvalidHash`, before taking a slot, unless: the variant is
`argon2id` and the version 19; iterations are 1 to 16; lanes 1 to 255; memory from 8 KiB per lane up to 1 GiB; the
salt 8 bytes (RFC 9106's minimum) to 64; and the key 16 to 64 bytes. A string over 512 bytes, well above the longest
hash within those bounds, is refused before it's decoded. The ceilings are fixed constants, not tied to
the configured values (Saif's call): far above any sane config, so lowering the config still verifies existing hashes,
while a corrupt or hostile row can't make one verification take gigabytes or minutes. The floors stop x/crypto
panicking and stop a truncated hash, such as one cut short by a narrow column, from leaving a key short enough for
wrong passwords to match. The salt and string ceilings stop a corrupt row with a megabytes-long salt from being
decoded and hashed outside the slot cap.

### 3. Operator parameters, zero meaning default

```go
type Config struct {
	MemoryBytes   int64 `mapstructure:"memory_bytes"   validate:"eq=0|gte=8388608,lte=1073741824"`
	Iterations    int   `mapstructure:"iterations"     validate:"gte=0,lte=16"`
	Parallelism   int   `mapstructure:"parallelism"    validate:"gte=0,lte=255"`
	MaxConcurrent int   `mapstructure:"max_concurrent" validate:"gte=0"`
}
```

Each zero resolves to a default: `DefaultMemoryBytes` (64 MiB), `DefaultIterations` (3) and `DefaultParallelism` (4),
RFC 9106's second recommended option, for when memory is constrained; and `runtime.GOMAXPROCS(0)` for concurrency, which
has no exported constant because it's read from the machine at startup. That default follows CPUs, not memory, and stays
(Saif's call): on a large node or without a CPU limit, the operator sets `max_concurrent` against the memory limit,
which the README's Configuration says. Memory is given in bytes, as cache's `max_bytes` is, and rounded down to whole
KiB, argon2's unit. The validate tags bound each field to the ranges a stored hash may hold (Decision 2), so a config
never produces a hash its own `Verify` would refuse; every problem is reported under its key.

### 4. Verify reports match and rehash

`Verify(ctx, password, hash) (Result, error)` with `Result{Match, NeedsRehash bool}`. It derives a key of the stored
key's length with the hash's own parameters and salt and compares in constant time (`crypto/subtle`). A wrong password
is `Match: false` with a nil error, so callers don't mistake a typo for a fault. `NeedsRehash` is set only on a match,
when the hash's memory, iterations or lanes differ from the configured ones, or its salt isn't 16 bytes or its key
32; a caller then
hashes the password again and stores it, which is how a parameter change spreads.

### 5. A cap on concurrent hashes

A buffered channel of `MaxConcurrent` slots: `Hash` and `Verify` take one before deriving, waiting under the caller's
context and failing with its error, hashing nothing, when it ends first, and release it with `defer`. At 64 MiB a hash,
100 simultaneous sign-ins would need 6.4 GB without it; with it they queue, and with Decision 2's ceiling no single
verification exceeds 1 GiB. A verification derives with its stored hash's memory, not the configured one, so the peak is
`MaxConcurrent` times the largest memory among stored hashes, at most 1 GiB each. Rate limiting per key (httpratelimit)
doesn't bound total memory, so both are needed.

### 6. Input limit

A password over 1024 bytes fails with `ErrTooLong` before taking a slot. argon2 has no limit of its own; the cap only
stops a huge input from wasting CPU, and is far above any real password or passphrase. Inputs are bytes as given: the
module doesn't normalise Unicode, so the app does it consistently, if at all.

## Risks / Trade-offs

- [The default concurrency cap follows CPUs, not memory] → A 64-core node with no CPU limit and a 1 GiB memory limit
  allows 64 hashes at once and can be killed in a burst. The default stays (Saif's call); the README tells operators
  to set `max_concurrent` against the memory limit on large nodes or without CPU limits.
- [Raising memory raises the per-sign-in footprint for every replica] → The cap bounds it at `MaxConcurrent` times
  the largest memory among stored hashes, which lowering memory doesn't shrink until old hashes are rehashed, and
  each stored hash at 1 GiB; the README says to size `max_concurrent` with the largest memory stored hashes may
  carry.
- [A PHC codec of our own] → About fifty lines over a fixed format, tested against malformed input and against a
  known-answer PHC string from the reference implementation (phc-winner-argon2, which, like x/crypto, takes no secret
  or associated data, unlike RFC 9106's vector), so other argon2id implementations read its hashes; cheaper than
  validating a lax library's output.
- [Waiting for a slot adds latency under bursts] → Intended: queueing beats exhausting memory; the caller's deadline
  bounds the wait.
- [Response timing reveals whether an account exists when sign-in skips Verify for unknown users] → The README shows
  verifying against a dummy hash made with `Hash` at startup, so it carries the current parameters and takes as long
  as a real sign-in.
- [A hand-built `Config` in tests below the stored-hash floors makes hashes `Verify` refuses, since `New` trusts its
  input] → The README gives test parameters inside the bounds (64 KiB, 1 iteration, 1 lane) and names the floor of
  8 KiB per lane.

## Review fixes

Round 1 of the implementation review (2026-12-12):

1. `acquire` selected between a free slot and `ctx.Done()`, and Go picks at random between ready cases, so a call
   whose context had already ended took the slot and derived about half the time. It now checks the context before
   the select and again after taking a slot, releasing it and returning the error, for `Hash` and `Verify`; a test
   repeats a cancelled call with a free slot 100 times and asserts `context.Canceled` and no derivation.
2. The decoder accepted leading zeros (`m=065536`), which PHC forbids, so a round trip changed the string. A
   parameter longer than one digit starting with 0 is now `ErrInvalidHash` (Decision 1).
3. The salt had a floor but no ceiling and the string no length cap, so a megabytes-long salt was decoded and hashed
   outside the slot cap. The salt is now at most 64 bytes and the string at most 512, both `ErrInvalidHash`
   (Decision 2, spec requirement "A stored hash is checked before it's used").
4. `NeedsRehash` ignored the salt, so a matching hash with a salt under 16 bytes was never upgraded. A salt that
   isn't 16 bytes now needs rehashing (Decision 4, spec requirement "A hash under other parameters needs
   rehashing").
5. The cap test only asserted at most 2 running, which a cap of 1 or a serial run also passed. Derivations now hold
   until two run at once and the test asserts a peak of exactly 2; checked to fail with a cap of 1.
6. `runtime.GOMAXPROCS` and `argon2.IDKey` are now doc links.

Round 2 (2026-12-12):

1. The README's sign-in example returned Verify's error as is for a known user (`ErrTooLong`, `ErrInvalidHash`) but
   wrong credentials for an unknown one, so responses revealed which accounts exist. Both now verify through one
   path: `ErrTooLong` and `ErrInvalidHash` (logged on the server) answer as wrong credentials, only a context ending
   while waiting comes back as an error, and an unknown user is refused even when the password matches the dummy.
2. The README sized memory as `memory_bytes` times `max_concurrent`, but a verification derives with its stored
   hash's memory. It now gives the peak as `max_concurrent` times the largest memory among stored hashes, at most
   1 GiB each (Decision 5, Risks).
3. The cancelled-waiter test cancelled before the waiter reached the select, so the check before waiting caught it
   and the select's `ctx.Done()` case went untested. It now runs in a `testing/synctest` bubble and cancels only
   after `synctest.Wait` shows the waiter blocked; removing that case deadlocks the bubble and fails the test.
4. The strict base64 encoding was a package-level variable; decode now builds it, and encode uses
   `base64.RawStdEncoding`, whose output is the same.

Round 3 (2026-12-12), nits; and the decision to keep `GOMAXPROCS` as the default cap, recorded in Decision 3 and
Risks, with the README's Configuration telling operators to set `max_concurrent` against the memory limit on large
nodes or without CPU limits:

1. The README's sign-in example answered a known user's corrupt hash at once, without deriving. It now also verifies
   against the dummy before answering wrong credentials, still logging it, and the timing claim is limited to hashes
   under the current parameters, since one under other parameters derives at its own cost.
2. A hand-built Config the validator never saw can make `Hash` panic (256 lanes cast to 0) or write hashes `Verify`
   refuses (memory under 1 KiB gives `m=0`). No clamping: the README's Standalone example validates its Config with
   configvalidator before `New`, and the godoc of `Config`, `Params.Config` and `New` say it must pass its validate
   tags, keeping the test parameters' exception for memory below the 8 MiB floor.
3. The proposal's stored-hash bullet now names the 64-byte salt ceiling and the 512-byte string cap.
4. Paragraphs past 120 columns in design.md and the spec delta are rewrapped.

## Migration Plan

One tier: `password` 0.1.0, new. Nothing to migrate.

## Rationale to roll up

At archive, write `docs/password.md` from Decisions 1-6, linked from the root README.

## Outcome

Shipped as one pull request carrying this archive: password 0.1.0. Decisions 1-6 are rolled into `docs/password.md`,
linked from the root README. It also covers the argon2 module on the mercator port list. No follow-ups started; a
pepper stays parked.
