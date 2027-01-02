# crypt

Encrypts values a service reads back, such as a user's token for another service, and signs values it later trusts, such as a reset link, under keys the operator lists and rotates. Every value is bound to the purpose it was made for, and encrypted values and signed tokens are standard JOSE: a compact JWE (A256KW, A256GCM) and a compact JWS (HS256) over a JWT.

## Configuration

The Config holds the keys. configloader validates it when it loads it.

| Field | Type | Description |
|-------|------|-------------|
| keys | []configvalue.Bytes | The keys, at least one, each a literal or a file: URI by [config/configvalue](../config/configvalue/README.md)'s rules, and each at least 32 bytes. A key is used byte for byte as given: a literal's text, or a file's whole contents, trailing newline included, with no base64 decoding. Configure every replica the same way, since a literal and a file holding the same text plus a newline are different keys. The first key encrypts and signs; every key decrypts and verifies. The list is read once, at startup; a key file's contents are re-read at most every 30 seconds, as it rotates. |

A Config without keys fails its validate tag under keys. A key under 32 bytes, as a literal or in its file, fails startup with ErrShortKey, naming its index, counting from 0; a rotated file holding one is rejected and logged, and the keys in use stay in use.

```yaml
crypt:
  keys:
    - file:///run/secrets/crypt-key-1
    - file:///run/secrets/crypt-key-2
```

Generate each key randomly, into a file, never from a passphrase: each key's derived subkeys are identified by their thumbprint, a hash of the key material, which is harmless only for random keys.

```bash
openssl rand -base64 32 > crypt-key-1
```

The file's contents, base64 text and trailing newline included, are the key.

Upgrading to 0.2.0: the typed calls are methods on the Keyring, and the functions are gone. Take the keyring out of the arguments and call the method on it: `crypt.SignValue(ctx, k, purpose, v, ttl)` is now `k.SignValue(ctx, purpose, v, ttl)`, and `crypt.VerifyValue`, `crypt.EncryptValue` and `crypt.DecryptValue` change the same way. Values and tokens made before the upgrade still open.

### Rotating keys

Each replica loads the keys list once, at startup, and re-reads only the contents of key files, at most every 30 seconds, after the platform's own secret sync delay. A refresh reads the files one after another, and the platform syncs each secret separately, so a change spanning two files can be read half-done: swapping two slot files' contents to reorder keys can load the same key twice and drop the other until the next refresh. So rotate by editing the list, each change a full rolling restart, finished on every replica before the next change starts:

1. Add the new key second, so every replica decrypts and verifies with it before any encrypts or signs with it.
2. Move it first, and keep the old key listed while encrypted values it made are still stored and tokens it signed are still live. Re-encrypt values reported as Previous only once this step has reached every replica: until then, a replica still on the old order sees values under the new key as Previous and would rewrite them under the old one.
3. Before removing the old key, confirm no stored value still opens with Previous set, or run the re-encryption over every stored value to completion; then remove it. A value it encrypted then fails to decrypt with ErrInvalid, for good, and a token it signed fails to verify with ErrInvalid.

Moving the new key first in one change would have replicas still on the old keys reject values and tokens made by those already on the new ones. Before removing a key, re-encrypt what it encrypted: Opened.Previous reports a value opened by a key other than the first, so callers re-encrypt it as they read it (see Usage). Replacing one key file's contents in place swaps that key for another without a restart, so it suits only retiring a leaked key, which is removed at once, accepting that what it encrypted is lost.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides the app's *Keyring from its Config and *slog.Logger. List it once; the app supplies or provides the Config from its own config. |
| Config | The keys, described under Configuration. |
| Keyring | Encrypts and signs with the first key, and decrypts and verifies with every key. Safe for concurrent use. |
| New | Returns a Keyring over Params.Config's keys. Fails with ErrNoKeys without keys, with ErrShortKey for a key under 32 bytes, with configvalue.ErrUnset for an empty key entry, which the validate tag doesn't catch, and with configvalue's errors for a key file it can't read. |
| Params | New's input. |
| Params.Config | The keys. |
| Params.Logger | Receives the keys' load and reload records. |
| Opened | What decrypting or verifying returns: the plaintext or payload and whether a previous key opened it. |
| Opened.Value | The decrypted plaintext or verified payload. |
| Opened.Previous | Reports that a key other than the first opened the value, so the caller can re-encrypt or re-issue it. |
| Keyring.Encrypt | Encrypts a plaintext for a purpose under the first key, wrapping a fresh content key each time, so the same plaintext gives a different value every call. |
| Keyring.Decrypt | Decrypts a value made for a purpose under any listed key. Fails with ErrInvalid for a value that was changed, was made for another purpose, names a key not in the list, or carries a header or algorithm Encrypt doesn't make. |
| Keyring.Sign | Signs a payload for a purpose under the first key, expiring after a ttl rounded up to the whole second, or never for a ttl of zero. Fails with ErrNegativeLifetime for a ttl below zero, signing nothing. |
| Keyring.Verify | Verifies a token made for a purpose under any listed key and returns its payload. Fails with ErrInvalid for a token that was changed, was made for another purpose, names a key not in the list, or carries a header or algorithm Sign doesn't make, and only then with ErrExpired for an expired one. |
| Keyring.EncryptValue | Encodes a value as JSON and encrypts it, as Keyring.Encrypt does. |
| Keyring.DecryptValue | Decrypts a value, as Keyring.Decrypt does, and decodes it from JSON into the type asked for, ignoring unknown fields and leaving missing ones zero; a JSON null decodes to the zero value. Fails with ErrDecode for a value that doesn't decode. |
| Keyring.SignValue | Encodes a value as JSON and signs it, as Keyring.Sign does, failing with ErrNegativeLifetime for a ttl below zero. |
| Keyring.VerifyValue | Verifies a token, as Keyring.Verify does, and decodes its payload from JSON into the type asked for, ignoring unknown fields and leaving missing ones zero; a JSON null decodes to the zero value. Fails with ErrDecode for a payload that doesn't decode. |
| ErrNoKeys | Building a Keyring from a Config without keys. |
| ErrShortKey | A key shorter than 32 bytes, carrying its index in the list, counting from 0. |
| ErrInvalid | A value or token that is malformed, changed, made for another purpose, under a key not in the list, or with a header or algorithm the Keyring doesn't make. It never says which. |
| ErrExpired | A genuine token for the purpose given whose expiry has passed. |
| ErrInvalidPurpose | Any operation given an empty purpose, which then encrypts, signs, decrypts and verifies nothing. |
| ErrDecode | A decrypted or verified value that doesn't decode into the type asked for. |
| ErrNegativeLifetime | Signing with a ttl below zero, as a deadline that has already passed gives. Nothing is signed, so a lapsed deadline never issues a token that never expires. |

## Usage

Every call names a purpose, such as github-token or password-reset, and a value or token made for one purpose fails for any other with ErrInvalid, so one can't be replayed where another is expected. Each listed key is expanded into separate encryption and signing keys, so an encrypted value never verifies as a token, nor a token decrypt.

A signed token is signed, not encrypted: anyone holding it can read its payload, and only the keyring can change it. Put nothing secret in a token; encrypt it instead.

Sizes: an encrypted value is about 240 bytes plus 4/3 of its plaintext, of which the wrapped content key is about 40 bytes (54 characters). A token from Keyring.SignValue is about 180 bytes, plus 4/3 of the purpose's length, plus about 22 bytes when it expires, plus about 1.8 times the value's JSON, which is base64 in the claim, then base64url in the token: for password-reset with a ttl, about 220 bytes plus 1.8 times the JSON.

### Standalone

```go
keyring, err := crypt.New(crypt.Params{
	Config: crypt.Config{Keys: []configvalue.Bytes{configvalue.Literal(key)}},
	Logger: logger,
})
if err != nil {
	return err
}

// An encrypted column.
sealed, err := keyring.Encrypt(ctx, "github-token", []byte(token))
if err != nil {
	return err
}

opened, err := keyring.Decrypt(ctx, "github-token", sealed)
if err != nil {
	return err
}

token = string(opened.Value)
```

### With fx

```go
app := fx.New(
	crypt.Module,
	fx.Provide(func(c AppConfig) crypt.Config { return c.Crypt }),
	fx.Invoke(register),
)
```

A signed reset link, expiring in an hour:

```go
type reset struct {
	UserID int64 `json:"user_id"`
}

func (h *Handler) sendReset(ctx context.Context, userID int64) error {
	token, err := h.keyring.SignValue(ctx, "password-reset", reset{UserID: userID}, time.Hour)
	if err != nil {
		return err
	}

	return h.mail.Send(ctx, userID, "https://example.com/reset?token="+url.QueryEscape(token))
}

func (h *Handler) reset(ctx context.Context, token string) (int64, error) {
	opened, err := h.keyring.VerifyValue[reset](ctx, "password-reset", token)

	switch {
	case errors.Is(err, crypt.ErrExpired):
		return 0, errLinkExpired
	case err != nil:
		return 0, errLinkInvalid
	}

	return opened.Value.UserID, nil
}
```

Lazy re-encryption, so a key can be removed once nothing it encrypted is left. It re-encrypts the plaintext as stored rather than the decoded struct: decoding drops fields this binary doesn't know, which a newer binary may have written during a rolling deploy. The write-back must be conditional on the value read, so a write landing in between isn't overwritten by the stale one; when no row matches, another write won, which is fine. And it runs only once step 2 of Rotating keys has reached every replica, here behind a resealing flag the app turns on then.

```sql
-- name: ResealCredentials :execrows
UPDATE credentials SET sealed = @new_sealed WHERE id = @id AND sealed = @old_sealed;
```

```go
type credentials struct {
	Login string `json:"login"`
	Token string `json:"token"`
}

func (s *Store) Credentials(ctx context.Context, id int64) (credentials, error) {
	sealed, err := s.queries.GetCredentials(ctx, id)
	if err != nil {
		return credentials{}, err
	}

	opened, err := s.keyring.Decrypt(ctx, "credentials", sealed)
	if err != nil {
		return credentials{}, err
	}

	if opened.Previous && s.resealing {
		resealed, err := s.keyring.Encrypt(ctx, "credentials", opened.Value)
		if err == nil {
			_, err = s.queries.ResealCredentials(ctx, db.ResealCredentialsParams{
				ID:        id,
				OldSealed: sealed,
				NewSealed: resealed,
			})
		}

		if err != nil {
			s.logger.WarnContext(ctx, "re-encrypting credentials failed", slog.Int64("id", id), slog.Any("error", err))
		}
	}

	var c credentials

	if err := json.Unmarshal(opened.Value, &c); err != nil {
		return credentials{}, err
	}

	return c, nil
}
```
