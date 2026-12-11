# crypt Specification

## Purpose

Lets a service encrypt values it reads back and sign values it later trusts, under keys the operator lists and
rotates, each value bound to the purpose it was made for.

## Requirements

### Requirement: The operator lists the keys

The keyring SHALL use the keys the operator lists, each a literal or a file, the first encrypting and signing and
every one decrypting and verifying. A list with no key SHALL fail startup with `ErrNoKeys`, and a key under 32 bytes
with `ErrShortKey`, naming its index, counting from 0. A key file SHALL be re-read as it changes; a changed set
holding a short key SHALL be rejected and logged, keeping the keys in use.

#### Scenario: A value from a previous key

- **GIVEN** a value encrypted when key A was first
- **WHEN** the list becomes B, A and the value is decrypted
- **THEN** it decrypts, and the result reports that a previous key was used

#### Scenario: A removed key

- **GIVEN** a value encrypted under key A
- **WHEN** the list becomes B alone and the value is decrypted
- **THEN** decryption fails with `ErrInvalid`

#### Scenario: A short key

- **WHEN** a listed key holds 16 bytes
- **THEN** startup fails with `ErrShortKey`, naming its index, counting from 0

#### Scenario: A rotated key file is picked up

- **GIVEN** a key listed as a file
- **WHEN** the file's contents change to a new 32-byte key and the reload interval passes
- **THEN** new values are encrypted and signed under the new key

#### Scenario: A rotated short key is rejected

- **GIVEN** a key listed as a file
- **WHEN** the file's contents change to 16 bytes and the reload interval passes
- **THEN** the change is logged as rejected, and values are still encrypted, decrypted, signed and verified with the
  keys in use

### Requirement: Encrypted values are authenticated and bound to a purpose

Encrypting SHALL produce a value that only the keyring can read and that fails to decrypt with `ErrInvalid` when it
was changed, was made for another purpose, names a key not in the list, or uses an algorithm other than the one the
keyring encrypts with. Encrypting the same plaintext twice SHALL give different values.

#### Scenario: A round trip

- **WHEN** a plaintext is encrypted for the purpose github-token and decrypted for the same purpose
- **THEN** the plaintext comes back

#### Scenario: Another purpose

- **WHEN** a value encrypted for github-token is decrypted for slack-token
- **THEN** decryption fails with `ErrInvalid`

#### Scenario: A changed value

- **WHEN** one byte of an encrypted value is changed and it's decrypted
- **THEN** decryption fails with `ErrInvalid`

#### Scenario: Another content encryption

- **WHEN** a value naming `enc: A128CBC-HS256` under a listed key is decrypted
- **THEN** decryption fails with `ErrInvalid`

### Requirement: Signed tokens carry their payload, purpose and expiry

Signing SHALL produce a token carrying its payload, readable without the key but changeable only with it, valid for
its purpose until its expiry, or until its key leaves the list when it has none. Verifying SHALL return the payload,
failing with `ErrInvalid` for one that was changed, names a key not in the list, uses another algorithm or was made for
another purpose, and only when none of those holds, with `ErrExpired` for an expired one.

#### Scenario: A valid token

- **WHEN** a payload is signed for password-reset with a lifetime of an hour and verified at once for password-reset
- **THEN** the payload comes back

#### Scenario: An expired token

- **WHEN** a token signed with a lifetime of a second is verified two seconds later
- **THEN** verification fails with `ErrExpired`

#### Scenario: A token for another purpose

- **WHEN** a token signed for password-reset is verified for email-verify
- **THEN** verification fails with `ErrInvalid`

#### Scenario: A token without expiry

- **WHEN** a payload is signed with no lifetime and verified a day later
- **THEN** the payload comes back

#### Scenario: An expired token for another purpose

- **WHEN** a token signed for password-reset with a lifetime of a second is verified two seconds later for
  email-verify
- **THEN** verification fails with `ErrInvalid`, not `ErrExpired`

#### Scenario: A token naming no algorithm

- **WHEN** a token with `alg: none` is verified
- **THEN** verification fails with `ErrInvalid`

#### Scenario: A token from a previous key

- **GIVEN** a token signed when key A was first
- **WHEN** the list becomes B, A and the token is verified
- **THEN** the payload comes back, and the result reports that a previous key was used

### Requirement: Only a zero lifetime never expires

Signing with a lifetime of zero SHALL produce a token without expiry; a negative lifetime SHALL fail with
`ErrNegativeLifetime`, signing nothing, so a lifetime computed from a passed deadline never issues a permanent token.

#### Scenario: A negative lifetime

- **WHEN** a payload is signed with a lifetime of minus an hour
- **THEN** signing fails with `ErrNegativeLifetime` and no token is returned

### Requirement: A purpose is required

Every call SHALL name a non-empty purpose; an empty one SHALL fail with `ErrInvalidPurpose` without encrypting,
signing, decrypting or verifying.

#### Scenario: An empty purpose

- **WHEN** a value is encrypted with an empty purpose
- **THEN** it fails with `ErrInvalidPurpose`

### Requirement: Encryption and signing use separate keys

The keys encrypting and the keys signing SHALL be derived separately from each listed key, so no key both encrypts
and signs, and a token from one SHALL never be accepted by the other.

#### Scenario: An encrypted value isn't a token

- **WHEN** an encrypted value is passed to verification
- **THEN** verification fails with `ErrInvalid`

### Requirement: Typed values round-trip as JSON

The typed functions SHALL encode a value as JSON before encrypting or signing it and decode it into the type asked
for after decrypting or verifying, ignoring unknown fields and leaving missing ones zero; a JSON null SHALL decode to
the type's zero value. A value that doesn't decode into the type SHALL fail with `ErrDecode`.

#### Scenario: A struct round-trips

- **WHEN** a struct is encrypted with the typed function and decrypted into the same type
- **THEN** every exported field comes back equal

#### Scenario: A struct that gained a field

- **WHEN** a value encrypted from a struct is decrypted into a struct with one more field
- **THEN** the shared fields come back and the new one is zero

#### Scenario: A value of another shape

- **WHEN** a value encrypted from a string is decrypted into a struct
- **THEN** it fails with `ErrDecode`
