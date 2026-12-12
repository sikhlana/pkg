# Proposal

## Why

http/httppagination signs cursors with its own HMAC-SHA256 over its own key list. crypt now provides keyed signing with rotation, file reload and per-use subkeys, so an app running both keeps two key lists and two signing paths. Moving cursors onto crypt leaves one operator key list per app and removes the last hand-rolled signer in the repo.

## What Changes

- **BREAKING** httppagination signs and verifies cursors through the app's `*crypt.Keyring`. `EncodeCursor` and `DecodeCursor` take the keyring instead of a `*Signer`.
- **BREAKING** httppagination drops its `Signer`, `New`, `Params`, `Module`, `Config` and the `ErrNoKeys` and `ErrShortKey` sentinels. The pagination signing keys are dropped; cursors are signed with the app's crypt keys.
- **BREAKING** The cursor format changes to a crypt token, so cursors issued before the deploy fail as `invalid_cursor` and clients start again from the first page. Cursors are about two to four times longer, which is still well within URL and header limits.
- Cursors stay bound to the listing's scope, which is still not sent. Cursors still never expire, and every failure is still the same 400 `invalid_cursor`.
- **BREAKING** httprouter's `pagination.Pages.Signer` becomes `Pages.Keyring`. A cursor handler with no keyring panics as one with no signer does today.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `httppagination`: cursors are signed through crypt. The signing-key rotation and configuration requirements move to crypt's own spec and are removed here.
- `httprouter`: cursor handlers resolve pages with the endpoint's keyring, and panic when it's unset.

## Impact

- **http/httppagination:** the exported API changes. The removals and changed signatures are listed above. It gains a requirement on crypt, so every importer compiles crypt and jwx, offset-only users included. Minor bump, to 0.4.0.
- **http/httprouter:** the exported API changes (`Pages.Keyring`). It requires crypt directly, since `Pages` holds a `*crypt.Keyring`. Minor bump, to 0.13.0, after httppagination 0.4.0 is published.
- **crypt:** unchanged. No new API; `docs/crypt.md` loses its reference to httppagination's separate key list.
- **Docs:** `docs/pagination.md` (signing and rotation) and `docs/crypt.md`.
- **Operators:** an app paging by cursor must configure crypt keys and can drop its pagination keys. Clients mid-scroll during the rolling deploy get `invalid_cursor` from any replica running the other version, until every replica runs the new one.
