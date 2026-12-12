# Spec Delta

## MODIFIED Requirements

### Requirement: Cursors are signed and scope-bound

A cursor SHALL be opaque to clients and signed by the server. Its signature SHALL cover the listing's scope: the request path and its query parameters other than `cursor` and `per_page`, in any order; the scope SHALL NOT be sent in the cursor. A cursor that doesn't decode, fails its signature, holds a key the endpoint can't read, or was issued for another scope SHALL fail as a 400 problem with code `invalid_cursor`, matching an exported sentinel, and SHALL NOT be read as the first page.

#### Scenario: Tampered cursor
- **WHEN** a client changes one character of a cursor
- **THEN** the response is a 400 problem with code `invalid_cursor` and the handler reads no rows

#### Scenario: Cursor from another listing
- **WHEN** a cursor issued for `/orders?status=open` is sent to `/orders?status=closed`
- **THEN** the response is a 400 problem with code `invalid_cursor`

#### Scenario: Page size and parameter order may change
- **WHEN** a cursor issued for `/orders?status=open&sort=created&per_page=20` is sent to `/orders?sort=created&status=open&per_page=50`
- **THEN** it is accepted and the page holds up to 50 items

#### Scenario: Scope stays off the wire
- **WHEN** a cursor is issued for `/orders?status=open`
- **THEN** neither the path nor the filter value appears in the cursor's decoded parts, nor in its payload once that is decoded from the token's claims

## ADDED Requirements

### Requirement: Cursors are signed by the app's crypt keyring

Cursors SHALL be signed under the first key the operator lists for the app's crypt keyring and SHALL verify under any listed key, so rotating the crypt keys rotates cursor signing. A cursor SHALL NOT expire. A value the keyring signed for another use SHALL NOT be accepted as a cursor.

#### Scenario: Previous crypt key still listed
- **WHEN** a new crypt key is put first and the old key stays second
- **THEN** cursors signed under the old key are still accepted, and new cursors are signed under the new key

#### Scenario: Crypt key removed
- **WHEN** the crypt key a cursor was signed under is removed from the list
- **THEN** the cursor fails as `invalid_cursor`

#### Scenario: Old cursor never expires
- **WHEN** a cursor issued a year ago is sent while its key is still listed
- **THEN** it is accepted

#### Scenario: Signed value from another use
- **WHEN** a token the same keyring signed for another purpose is sent as a cursor
- **THEN** the response is a 400 problem with code `invalid_cursor`

## REMOVED Requirements

### Requirement: Signing keys rotate
**Reason**: Cursors are signed by the app's crypt keyring, whose own spec makes the same rotation guarantee: the first key signs and every listed key verifies. Keys rotate by editing crypt's key list, one rolling restart per step, as crypt's README describes.
**Migration**: Rotate the app's crypt keys instead of pagination keys. Rotation of cursor signing is covered by the scenarios under "Cursors are signed by the app's crypt keyring".

### Requirement: Signing key configuration
**Reason**: httppagination has no config of its own any more. Key presence, length and rejection of a short rotated key are crypt's requirement "The operator lists the keys".
**Migration**: Drop `httppagination.Module` and its config, keys included; don't move them into crypt, where they would also sign and encrypt every other crypt value. An app without crypt keys lists `crypt.Module` and configures fresh ones (`keys`, at least 32 bytes each).
