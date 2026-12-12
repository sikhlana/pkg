# Crypt

Why [crypt](../crypt/README.md) makes the promises it does.

## JOSE, through a maintained library

An encrypted value is a compact JWE (`alg: A256KW`, `enc: A256GCM`) and a signed token a compact JWS (`alg: HS256`) over a JWT carrying `aud`, an optional `exp` and the payload. Both name their key in `kid`. github.com/lestrrat-go/jwx/v3 builds and parses them. A format of our own would be smaller, but it would mean defining and parsing key ids, expiry and audience ourselves, for a problem JOSE already standardises; hand-rolling even a subset of JOSE invites the mistakes it's known for, which a maintained library has already met.

`A256KW` wraps a fresh random content key for every value under the derived key, so no GCM nonce budget builds up under one key. With `dir`, every value under the current key would share one GCM key and its limit of about 2^32 random nonces, which a caller encrypting on every request reaches in weeks, not years. The cost is about 40 bytes a value. JOSE registers no XChaCha20-Poly1305, so the cipher is AES-256-GCM.

## Every header pinned

jwx pins the key-wrap algorithm from the key it's given but reads the content encryption from the token, so a JWE naming `A128CBC-HS256`, which also takes a 32-byte key, would decrypt. So decrypting checks that the protected headers are exactly `alg: A256KW`, `enc: A256GCM`, `kid` and the purpose, rejecting `zip`, `crit` or anything else, and verifying accepts only `HS256` with `alg`, `kid` and `typ`. The checks run in the key provider jwx calls before it unwraps or verifies anything, so a value failing them is never decrypted, and JOSE's algorithm confusion has no way in.

## One key list, a key per use

The operator lists one set of keys, which also sign httppagination's cursors. Each is stretched with HKDF-SHA256 into an encryption key and a signing key, so one list rotates both and no key does two jobs, which is the classic way shared-key schemes go wrong. The HKDF info strings are wire constants: changing them, even for a new major import path, would make every issued value unreadable. Each derived key is named by its RFC 7638 thumbprint, so a value finds its key in one lookup rather than by trying every key, and encryption and signing names never collide. The thumbprint hashes secret material, harmless for random keys, which is why keys are generated randomly rather than typed as passphrases.

## A value belongs to its purpose

Every call names a purpose, carried in `aud` for a token and in an authenticated JWE header for an encrypted value. A value made for one purpose fails for another, so a password-reset token can't be replayed as an email verification, nor a ciphertext moved from one column to another. There's no default purpose, so forgetting one is an error rather than a shared bucket.

## Errors say as little as they can

Malformed input, tampering, an unknown key, a wrong purpose and a wrong header all fail with one `ErrInvalid`, so a probe learns nothing about which check it tripped. Expiry is separate, so a handler can tell someone their link expired, but it's checked last: an expired token presented for another purpose is invalid, never revealing that it's genuine somewhere else. A value opened with a previous key says so, so callers re-encrypt or re-issue when convenient instead of running a migration.
