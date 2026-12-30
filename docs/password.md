# Password

Why [password](../password/README.md) makes the promises it does.

## argon2id, and a codec of our own

Passwords are hashed with argon2id, the first choice of RFC 9106 and OWASP: memory-hard, so a stolen hash costs an attacker memory as well as time on every guess, which GPUs are poor at, and with no 72-byte cap as bcrypt has. `golang.org/x/crypto/argon2` derives the key. The PHC string that stores it, `$argon2id$v=19$m=<KiB>,t=<iterations>,p=<lanes>$<salt>$<key>`, is written and read by a short, strict codec in the module: each field in a fixed order, no leading zeros, strict base64 without padding or line breaks. The usual library for this, `alexedwards/argon2id`, parses with `fmt.Sscanf`, accepts values that make x/crypto panic and returns raw errors, so it would have handed over a lax parse to check again. Only argon2id is supported, hashing or verifying: there's no bcrypt path for migrating from another scheme.

## A stored hash is checked before it's trusted

A hash carries its own parameters, and `Verify` derives with them, so a stored hash decides how much memory and time a verification takes. Every field is checked first: iterations 1 to 16, lanes 1 to 255, memory from 8 KiB a lane up to 1 GiB, a salt of 8 to 64 bytes, a key of 16 to 64 bytes, and the whole string under 512 bytes. The ceilings are fixed, not tied to the configuration, so lowering the parameters still verifies older hashes, while a corrupt or hostile row can't make one verification take gigabytes or minutes. The floors matter as much: x/crypto panics on zero iterations or lanes, and a hash truncated by a narrow column could leave a key short enough for wrong passwords to match.

## Raising the cost, spread over sign-ins

Memory comes from operator config, since it follows the replica's memory limit, while iterations and lanes are the developer's `Settings.Iterations` and `Settings.Parallelism`, the same in every environment, since raising them is a code change that spreads by rehashing at sign-in. All three default to RFC 9106's option for constrained memory: 64 MiB, 3 iterations, 4 lanes. When they change, existing hashes still verify under their own parameters, and `Verify` reports `NeedsRehash` on a match whose hash differs from the current settings, so the caller hashes the password again and stores it. The cost rises with hardware as users sign in, without a migration or a forced reset. A wrong password is a non-match, never an error, so a typo isn't mistaken for a fault.

## Memory is bounded, not just rate

Each hash takes its memory for the length of the derivation: 100 sign-ins at once at 64 MiB need 6.4 GB. A semaphore caps how many run together, and a caller waiting for a slot gives up when its context ends, hashing nothing. Rate limiting per client doesn't bound total memory, so the two work together. The cap defaults to the number of CPUs available, which follows cores rather than memory: on a large node, or one without a CPU limit, set it against the memory limit, remembering that an old or corrupt hash derives with its own memory, up to 1 GiB.

The cap bounds what the running hashes hold, not what finished ones leave behind. x/crypto allocates a fresh buffer for each hash and offers no way to reuse one, and Go's collector lets garbage build up before it runs, so a long queue holds several times the running hashes' memory. A `GOMEMLIMIT` makes the collector keep up, though not exactly, so the replica's limit needs room above it ([sizing](../password/README.md#sizing-memory-with-max_concurrent)).

## Sign-in shouldn't reveal accounts

When a user doesn't exist, skipping `Verify` answers faster than a real check, so response times reveal which accounts exist. The README's sign-in example verifies an unknown user against a dummy hash made at startup, answers every failure the same way, and treats a corrupt stored hash like a wrong password after verifying against the dummy, so known and unknown users look the same from outside.
