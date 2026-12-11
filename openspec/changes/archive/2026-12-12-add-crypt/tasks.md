# Tasks

One tier (design Migration Plan). `crypt` is new and starts at 0.1.0.

## 1. Scaffolding

- [x] 1.1 Create `crypt/` with a `go.mod` for `go.saifmahmud.name/pkg/crypt` (go directive from `.go-version`,
  requiring github.com/lestrrat-go/jwx/v3 at its latest release, config/configvalue, fx and testify), a `VERSION` of
  0.1.0, a `Makefile` including `make/module.mk`, and run `make gowork`. Done when `go build ./...` passes and
  `go.work` lists the module.

## 2. Keys and config

- [x] 2.1 `config.go`, `errors.go`, `crypt.go`: `Config`; `ErrNoKeys`, `ErrShortKey`, `ErrInvalid`, `ErrExpired`,
  `ErrInvalidPurpose`, `ErrDecode`; `Keyring`, `Params`, `New` and `Opened`, opening the keys with `configvalue.Open`
  and deriving the encryption and signing subkeys with HKDF-SHA256 (the frozen info strings) and their RFC 7638
  thumbprint kids on every load, with time read through an unexported `now` set from `export_test.go`, and the
  empty-purpose check every operation calls (design Decisions 3, 4, 6 and 7). Test "The operator lists the keys" (no
  keys, a short key with its position, a rotated key file picked up, a rotated short key rejected and logged with the
  old keys kept, using a short reload interval) and that encryption and signing kids differ. Done when the tests run and
  pass.

## 3. Encryption and signing

- [x] 3.1 `encrypt.go`: `Encrypt` and `Decrypt` as compact JWE `A256KW`/`A256GCM`, the purpose in the `pur` protected
  header, every header pinned before decrypting, `Opened.Previous` (Decisions 1, 2, 4, 5). Test "Encrypted values are
  authenticated and bound to a purpose" (round trip, another purpose, a changed byte, an unknown kid, a JWE naming
  `enc: A128CBC-HS256` under a listed key, one naming `alg: dir`, one with `zip` or `crit`, two encryptions differing,
  a previous key reported, a removed key failing). Done when they run and pass.
- [x] 3.2 `sign.go`: `Sign` and `Verify` as compact JWS `HS256` over a JWT with `aud`, `exp` rounded up to the second
  when a ttl is given, no `iat` or `nbf`, and the `dat` claim; checks in the order signature and `kid`, purpose,
  expiry; the clock passed to jwx with `jwt.WithClock` (Decisions 1, 2, 5, 6). Test "Signed tokens carry their
  payload, purpose and expiry" with the clock moved through `now` (valid, expired, an expired token for another
  purpose giving `ErrInvalid`, no expiry a day later, a changed token, `alg: none`, `HS512`, `crit`, a previous key
  reported) and "Encryption and signing use separate keys" (an encrypted value fails Verify, a token fails Decrypt).
  Done when they run and pass.
- [x] 3.3 `value.go`: the typed `EncryptValue`, `DecryptValue`, `SignValue` and `VerifyValue` with the signatures in
  Decision 6, encoding with `encoding/json`, decoding leniently, and `ErrDecode` for a value that doesn't decode,
  calling the empty-purpose check from 2.1. Test "Typed values round-trip as JSON" (round trip, a struct that gained a
  field, a value of another shape) and "A purpose is required" for each of the eight operations. Done when they run and
  pass.

## 4. Module and docs

- [x] 4.1 `module.go`: `Module` providing `*Keyring`. Test under `fxtest.New` with a supplied `Config`. Done when it
  runs and passes.
- [x] 4.2 `crypt/README.md`: Configuration with YAML, the rotation steps and how to generate a key
  (`openssl rand -base64 32` into a file, never a passphrase); Exported Members; Usage with Standalone and With fx (an
  encrypted column, a signed reset link, lazy re-encryption with `Previous`); that signed tokens are readable by
  anyone; the sizes (about 40 bytes of key wrap per encrypted value, a typed signed payload about 1.8 times its JSON).
  Root README Modules row. Done when every exported symbol has a row and the tables have even columns.
- [x] 4.3 Verification on `crypt`: `make fix`, `make lint`, `make test` (race), `make vulncheck`. Done when all four
  pass.
- [x] 4.4 `make sweep` across every module. If it fails, fix and repeat 4.3 and 4.4 until it passes.

## 5. Review fixes (round 1)

- [x] 5.1 Fix the six round-1 review findings recorded in design.md's Review fixes: `ErrNegativeLifetime` for a
  negative ttl in `Sign` and `SignValue` with tests, the README re-encryption example re-encrypting raw plaintext,
  local header arrays, one jwx parse per Decrypt and Verify through key providers, list-only rotation in the README,
  and "index, counting from 0" for `ErrShortKey`. Done when the tests run and pass.
- [x] 5.2 Repeat 4.3 and 4.4 on the fixes. Done when they pass.

## 6. Review fixes (round 2)

- [x] 6.1 Fix the three round-2 review findings recorded in design.md's Review fixes: a compare-and-swap write-back
  in the README's re-encryption example, re-encryption gated on step 2 reaching every replica with a check before
  step 3 (README and design.md Risks), and one token-to-bytes conversion in `Verify`. Done when the tests pass.
- [x] 6.2 Repeat 4.3 and 4.4 on the fixes. Done when they pass.

## 7. Review fixes (round 3)

- [x] 7.1 Fix the four round-3 nits recorded in design.md's Review fixes: JSON null documented as decoding to the zero
  value, the unreachable header checks removed, the SignValue size formula, and `configvalue.ErrUnset` among New's
  failures. Done when 4.3 and 4.4 pass again.

## Workflow follow-up

- Archive the change on its branch, recording deviations and review fixes in design.md and writing `docs/crypt.md`
  from the flagged rationale, linked from the root README.
