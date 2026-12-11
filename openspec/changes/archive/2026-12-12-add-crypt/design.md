# Design

## Context

httppagination's `Signer` is the repo's only key ring: `keys []configvalue.Bytes`, each at least 32 bytes, the first
signing and every one verifying, opened with `configvalue.Open` so key files are re-read at most every
`configvalue.DefaultInterval` and a rotated set with a short key is rejected and logged. The operator's rotation steps
(add the new key second, move it first, drop the old one) live in its README. cache's typed reads decode JSON
leniently, so a stored value outlives a struct gaining or losing a field. See proposal.md for why.

## Goals / Non-Goals

**Goals:**

- Authenticated encryption and signed tokens from one operator key list, rotated without breaking issued values.
- Standard formats (JOSE) through a maintained library, with every header pinned.
- The same config shape and rotation procedure as httppagination.

**Non-Goals:**

- Asymmetric signing, JWKS, verifying other issuers' tokens: a later module nested under `crypt/`.
- Moving httppagination onto `crypt` (a follow-up).
- Password hashing (its own module).
- A re-encryption command: callers re-encrypt lazily when told a previous key was used.
- Telemetry.

## Decisions

### 1. JOSE through jwx v3

`Encrypt` returns a compact JWE with `alg: A256KW` and `enc: A256GCM`; `Sign` returns a compact JWS with `alg: HS256`
whose payload is a JWT carrying `aud` (the purpose), `exp` when a lifetime is given, and the caller's payload as a
base64 private claim, `dat`. Both carry `kid` in the protected header. github.com/lestrrat-go/jwx/v3 builds and parses
them: a maintained library implementing the whole of JOSE, where hand-rolling even a subset invites the mistakes JOSE
is known for. A custom envelope was the alternative: smaller, but a format of our own, with key ids, expiry and
audience to define and parse ourselves.

`A256KW` gives each value a fresh random content key, wrapped by the derived encryption key, so no GCM nonce budget
builds up under one key: with `dir`, every value under the current key would share one GCM key and its 2^32 random
nonce limit, which a per-request caller at 1,000 values a second reaches in about 50 days. It costs about 40 bytes a
value. JOSE registers no XChaCha20-Poly1305, so AES-256-GCM it is.

### 2. Every header pinned

`Decrypt` parses the JWE and rejects, with `ErrInvalid` and before decrypting, any protected header other than
`alg: A256KW` and `enc: A256GCM` with `kid` and the purpose, so `zip`, `crit` or another `enc` fail even where jwx
would accept them: jwx pins `alg` from the key but reads `enc` from the token, so a JWE naming `A128CBC-HS256` would
otherwise be decrypted. `Verify` accepts only `HS256` and likewise rejects `crit`, so a token naming `none`, another
algorithm or another key type fails.

### 3. One key list, derived subkeys

Each listed key is expanded with HKDF-SHA256 (`crypto/hkdf`) into a 32-byte encryption key and a 32-byte signing key,
with the info strings `go.saifmahmud.name/pkg/crypt encrypt` and `go.saifmahmud.name/pkg/crypt sign` and no salt. The
info strings are wire constants: they never change, a future `crypt/v2` import path included, or every issued value
breaks. One list rotates both, and no key does two jobs. The derived keys are rebuilt whenever the configvalue reloader
yields a new set. Each derived key, as an `oct` JWK, has its RFC 7638 thumbprint as `kid`, so encryption and signing
kids never collide and a value picks its key in one lookup instead of trying every key. The thumbprint hashes secret
material, harmless for random keys, so the README says to generate keys randomly (`openssl rand -base64 32` into a
file), never as passphrases. Two lists were the alternative: explicit separation, but two rotations and twice the
secrets.

### 4. Purpose binding

`Sign` sets `aud` to the purpose; `Encrypt` puts it in the private protected-header parameter `pur`, which A256GCM
authenticates. A value made for one purpose fails for another, so a token or ciphertext can't be replayed elsewhere. An
empty purpose fails with `ErrInvalidPurpose` before any crypto.

### 5. Errors, check order and previous keys

`ErrInvalid` covers malformed input, tampering, an unknown `kid`, a wrong purpose and a wrong header, never saying
which, so a probe learns nothing. `ErrExpired` stays apart so a handler can say a link expired. `Verify` checks in a
fixed order, signature and `kid`, then purpose, then expiry, checking `aud` itself before running jwx's validation,
which checks `exp` first: so an expired token presented for another purpose is `ErrInvalid`, never revealing it's
genuine elsewhere. `Decrypt` and `Verify` return an `Opened` whose `Previous` field reports a key other than the first
opened it, so a caller re-encrypts or re-issues when convenient. Key material never reaches an error or a log.

### 6. API, exposure and time

```go
type Opened[T any] struct { Value T; Previous bool }

func (k *Keyring) Encrypt(ctx context.Context, purpose string, plaintext []byte) ([]byte, error)
func (k *Keyring) Decrypt(ctx context.Context, purpose string, value []byte) (Opened[[]byte], error)
func (k *Keyring) Sign(ctx context.Context, purpose string, payload []byte, ttl time.Duration) (string, error)
func (k *Keyring) Verify(ctx context.Context, purpose, token string) (Opened[[]byte], error)

func EncryptValue[T any](ctx context.Context, k *Keyring, purpose string, v T) ([]byte, error)
func DecryptValue[T any](ctx context.Context, k *Keyring, purpose string, value []byte) (Opened[T], error)
func SignValue[T any](ctx context.Context, k *Keyring, purpose string, v T, ttl time.Duration) (string, error)
func VerifyValue[T any](ctx context.Context, k *Keyring, purpose, token string) (Opened[T], error)
```

A singleton `*Keyring` from `New(Params{Config, Logger})`, provided by `Module`; the typed functions are package
functions, as cache's are, since methods can't take type parameters. They encode with `encoding/json` and decode
leniently, unknown fields ignored and missing ones left zero, as cache does, so a stored value or live token outlives
its struct gaining or losing a field (Saif's choice); a value that doesn't decode into the type fails with a new
`ErrDecode`, and one that can't be encoded with the encoder's error. A ttl of zero signs without `exp`; a positive
one sets `exp` to now plus the ttl rounded up to the whole second; a negative one fails `Sign` and `SignValue` with
`ErrNegativeLifetime`, signing nothing, so a ttl computed from a deadline that has passed fails closed instead of
issuing a token that never expires. `Sign` never sets `iat` or `nbf`, so no
clock leeway is needed: a verifier whose clock runs a little behind only accepts a token slightly past its `exp`. The
keyring reads time through an unexported `now`, `time.Now` outside tests, passed to jwx with `jwt.WithClock`, so tests
move the clock without sleeping.

### 7. Config

`Config{Keys []configvalue.Bytes}` under `crypt.keys`, `validate:"required,min=1"`, as httppagination's. The README
carries the same rotation steps, naming both encrypted values and tokens as what an old key keeps readable, says
signed tokens are readable by anyone (signed, not confidential), and notes their size: a typed signed payload is JSON,
then base64 in the claim, then base64url, about 1.8 times the JSON.

## Risks / Trade-offs

- [A removed key makes everything it encrypted unreadable] → The README says to keep a key listed until stored values
  are re-encrypted, using `Previous` to find them.
- [Re-encrypting mid-rotation moves values back to the old key] → While step 2 rolls out, a replica still on the old
  order sees values under the new key as `Previous`. The README says to re-encrypt only once step 2 has reached every
  replica, and before step 3 to confirm no stored value still opens with `Previous` set, or to run the re-encryption
  to completion.
- [A lazy write-back overwrites a newer write] → The README's example writes back with a compare-and-swap on the
  sealed bytes it read, where no row matching is fine.
- [JOSE values are larger than a custom envelope] → Fine for columns and links; the README gives the sizes.
- [jwx is a sizeable dependency] → It's the maintained JOSE library; a hand-rolled subset would be worse.
- [jwx accepting headers we don't pin] → Decision 2 rejects them before decrypting or verifying, with tests per header.

## Migration Plan

One tier: `crypt` 0.1.0, new. Nothing to migrate.

## Review fixes

Round 1 of the implementation review (2026-12-11):

1. A negative ttl signed a token without `exp`, so a lapsed deadline issued a permanent token. Only zero now means no
   expiry; a negative ttl fails with the new `ErrNegativeLifetime` (Decision 6, spec requirement "Only a zero
   lifetime never expires").
2. The README's lazy re-encryption example re-encrypted the decoded struct, dropping fields an older binary doesn't
   know during a rolling deploy. It now re-encrypts the plaintext bytes and decodes after.
3. The pinned header lists were package-level slices; they're now arrays local to the pinning functions.
4. Decrypt parsed the JWE twice and Verify the JWS three times. jwx v3 can't decrypt or verify an already-parsed
   message (`WithMessage` is output only), so each now makes one jwx call with a `KeyProvider` that pins the headers
   and picks the key by kid from the message jwx parsed; jwx asks for keys before unwrapping or checking a signature,
   so the headers are still checked first. Verify decodes the verified claims with `json.Unmarshal` into `jwt.New()`
   instead of re-parsing with `jwt.Parse`. Per request: one jwx parse each, plus `isCompact`'s byte scan.
5. Rotating by swapping slot files can be read half-done, since a refresh reads files one after another and secrets
   sync separately. The README now rotates by editing the list only, keeping in-place file replacement for retiring
   a leaked key.
6. `ErrShortKey` carries a zero-based index; the godoc, README and spec now say "index, counting from 0", as
   httppagination does.

Round 2 (2026-12-11):

1. The re-encryption example wrote back unconditionally, so a write between the read and the write-back was lost. It
   now writes back with a compare-and-swap on the sealed bytes read, and the prose says the write must be
   conditional.
2. Re-encrypting on `Previous` during step 2 rewrote values under the old key on lagging replicas, which step 3 then
   made unreadable. The README gates re-encryption on step 2 reaching every replica and checks for remaining
   `Previous` values before step 3; Risks records both.
3. Verify converted the token to bytes twice; it now converts once.

Round 3 (2026-12-11), nits:

1. A stored JSON null decodes to the zero value without `ErrDecode`, as cache's reads do. Kept lenient; the typed
   functions' godocs, the README and the spec's typed-values requirement now say so.
2. The unprotected-header, signature-count and public-header checks couldn't run once `isCompact` passed, since
   jwx's compact parsers never set them; removed. `pinnedSignHeaders` now takes the signature jwx hands the key
   provider.
3. The README's `SignValue` size left out `exp` and the purpose in `aud`; it now gives the formula (about 180 bytes,
   plus 4/3 of the purpose, plus about 22 with an expiry, plus 1.8 times the JSON), measured at 203 bytes for "p" and
   221 for "password-reset" with a one-hour ttl and an empty payload.
4. An empty key entry passes the validate tag and fails at startup with `configvalue.ErrUnset`; New's godoc and the
   README now list it. No new validation, matching httppagination.

## Rationale to roll up

At archive, write `docs/crypt.md` from Decisions 1-5, linked from the root README.

## Outcome

Shipped as one pull request carrying this archive: crypt 0.1.0. Decisions 1-5 are rolled into `docs/crypt.md`, linked
from the root README. Follow-ups, none started: an asymmetric signing module nested under `crypt/` (generated key
pairs, a JWKS endpoint, verifying other issuers); moving httppagination's cursor signer onto `crypt.Sign`.
