# Proposal

## Why

Services keep secrets they must read back, such as a user's token for another service, and hand out values they must
later trust, such as a reset link or an unsubscribe token. Each needs authenticated encryption or signing under keys
the operator can rotate without breaking what was issued before. Laravel's `crypt` covers both from one app key with
previous keys still accepted; this repo has only httppagination's cursor signer, private to that module.

## What Changes

- New module `crypt`: a `*crypt.Keyring` over the keys the operator lists in `crypt.keys` (the first is current; every
  one still decrypts and verifies; key files re-read as they rotate), with:
  - `Encrypt`/`Decrypt`: authenticated encryption, as a compact JWE (`A256KW`, `A256GCM`);
  - `Sign`/`Verify`: a signed, optionally expiring token, as a compact JWS (`HS256`) carrying the payload;
  - typed `EncryptValue`/`DecryptValue`/`SignValue`/`VerifyValue` over JSON.
- Every call names a purpose, bound into the token, so a value made for one purpose fails for another.
- Encryption and signing keys are derived from each configured key with HKDF, so one key list serves both without one
  key doing two jobs; each derived key is identified by its RFC 7638 thumbprint in the `kid` header.
- `Decrypt` and `Verify` report whether a previous key was used, so callers re-encrypt or re-issue lazily.
- The typed functions decode leniently, as cache does, so stored values and live tokens outlive struct changes.
- Asymmetric signing (generated key pairs, a JWKS endpoint, verifying other issuers) is a later, separate module
  nested under `crypt/`, not part of this change.

## Capabilities

### New Capabilities

- `crypt`: authenticated encryption and signed tokens under an operator-rotated key list, bound to a purpose.

### Modified Capabilities

None.

## Impact

- `crypt`: new module at 0.1.0. Exposure: a singleton `*Keyring` provided by `Module`, with typed package functions
  over it. It has a `Module` and a `Config`, and no runner. Dependencies: `github.com/lestrrat-go/jwx/v3` (JOSE),
  `config/configvalue` (keys from literals or files), fx, testify. Root README row and `go.work` registration.
- No other module changes. httppagination keeps its own signer; moving it onto `crypt` is a follow-up.
