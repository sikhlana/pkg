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
`strconv.ParseUint` over each field, strict base64 decoding that refuses padding, CR and LF, and every field in the
fixed order, nothing extra. `github.com/alexedwards/argon2id` was considered and dropped (Saif's call): its v1.0.0 also
parses with `fmt.Sscanf`, accepts zero iterations, zero lanes and empty keys that make x/crypto panic, returns raw
`fmt` and base64 errors, and its fixes since 2023 are unreleased, so it would hand over a lax parse to validate again.
The salt is 16 random bytes from `crypto/rand` and the key 32 bytes, both fixed.

### 2. Every stored field checked before deriving

`Verify` decodes the hash, then refuses it with `ErrInvalidHash`, before taking a slot, unless: the variant is
`argon2id` and the version 19; iterations are 1 to 16; lanes 1 to 255; memory from 8 KiB per lane up to 1 GiB; the
salt at least 8 bytes (RFC 9106's minimum); and the key 16 to 64 bytes. The ceilings are fixed constants, not tied to
the configured values (Saif's call): far above any sane config, so lowering the config still verifies existing hashes,
while a corrupt or hostile row can't make one verification take gigabytes or minutes. The floors stop x/crypto
panicking and stop a truncated hash, such as one cut short by a narrow column, from leaving a key short enough for
wrong passwords to match.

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
RFC 9106's second recommended option, for when memory is constrained; and `runtime.GOMAXPROCS(0)` for concurrency,
which has no exported constant because it's read from the machine at startup. Memory is given in bytes, as cache's
`max_bytes` is, and rounded down to whole KiB, argon2's unit. The validate tags bound each field to the ranges a
stored hash may hold (Decision 2), so a config never produces a hash its own `Verify` would refuse; every problem is
reported under its key.

### 4. Verify reports match and rehash

`Verify(ctx, password, hash) (Result, error)` with `Result{Match, NeedsRehash bool}`. It derives a key of the stored
key's length with the hash's own parameters and salt and compares in constant time (`crypto/subtle`). A wrong password
is `Match: false` with a nil error, so callers don't mistake a typo for a fault. `NeedsRehash` is set only on a match,
when the hash's memory, iterations or lanes differ from the configured ones or its key isn't 32 bytes; a caller then
hashes the password again and stores it, which is how a parameter change spreads.

### 5. A cap on concurrent hashes

A buffered channel of `MaxConcurrent` slots: `Hash` and `Verify` take one before deriving, waiting under the caller's
context and failing with its error, hashing nothing, when it ends first, and release it with `defer`. At 64 MiB a
hash, 100 simultaneous sign-ins would need 6.4 GB without it; with it they queue, and with Decision 2's ceiling no
single verification exceeds 1 GiB. Rate limiting per key (httpratelimit) doesn't bound total memory, so both are
needed.

### 6. Input limit

A password over 1024 bytes fails with `ErrTooLong` before taking a slot. argon2 has no limit of its own; the cap only
stops a huge input from wasting CPU, and is far above any real password or passphrase. Inputs are bytes as given: the
module doesn't normalise Unicode, so the app does it consistently, if at all.

## Risks / Trade-offs

- [Raising memory raises the per-sign-in footprint for every replica] → The cap bounds it at `MaxConcurrent` times
  memory, and each stored hash at 1 GiB; the README says to size memory and `max_concurrent` together.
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

## Migration Plan

One tier: `password` 0.1.0, new. Nothing to migrate.

## Rationale to roll up

At archive, write `docs/password.md` from Decisions 1-6, linked from the root README.
