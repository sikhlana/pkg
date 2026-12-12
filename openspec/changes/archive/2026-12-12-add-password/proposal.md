# Proposal

## Why

Services that sign users in need to store passwords so a stolen database doesn't give them away, and to raise the cost
of cracking as hardware gets faster without forcing every user to reset. Laravel's `hash` does this with bcrypt and a
rehash-on-login check; this repo has nothing, and a sibling codebase hand-rolls argon2id with its parameters fixed in
code and its PHC string parsed with `Sscanf`, unchecked, so a corrupt row can crash it.

## What Changes

- New module `password`: a `*password.Hasher` that hashes with argon2id into a PHC string carrying its own
  parameters, and verifies a password against such a string, reporting whether it matched and whether the hash should
  be redone under the current parameters (rehash on login).
- The cost parameters (memory, iterations, parallelism) come from operator config, with RFC 9106's recommendation for
  constrained memory as the default (64 MiB, 3 iterations, 4 lanes); a hash made under other parameters still
  verifies.
- Every field of a stored hash is checked before deriving: a hash with parameters outside fixed bounds (more than
  1 GiB or 16 iterations, a salt shorter than 8 bytes or longer than 64, too short a key, or a string over 512 bytes)
  is refused, so a corrupt or hostile row can't crash the process, exhaust memory, or let wrong passwords match.
- Concurrent hashes are capped (by default at `GOMAXPROCS`), so a burst of sign-ins queues instead of
  exhausting memory; a caller waiting for a slot gives up when its context ends.
- A password over 1024 bytes is refused without being hashed.
- argon2id only: no bcrypt hashing or verification.

## Capabilities

### New Capabilities

- `password`: hashing passwords with argon2id under operator-tuned parameters, verifying them, and reporting when a
  hash should be redone.

### Modified Capabilities

None.

## Impact

- `password`: new module at 0.1.0. Exposure: a singleton `*Hasher` provided by `Module`. It has a `Module` and a
  `Config`, and no runner. Dependencies: `golang.org/x/crypto` (argon2), `config/configvalidator`, fx, testify; the
  PHC encoding is the module's own. Root README row and `go.work` registration.
- No other module changes.
