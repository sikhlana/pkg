package crypt_test

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/crypt"
)

// purpose is the purpose the key tests encrypt and sign for.
const purpose = "github-token"

// readable reports whether k decrypts value for purpose.
func readable(t *testing.T, k *crypt.Keyring, value []byte) bool {
	t.Helper()

	_, err := k.Decrypt(t.Context(), purpose, value)

	return err == nil
}

// trusted reports whether k verifies token for purpose.
func trusted(t *testing.T, k *crypt.Keyring, token string) bool {
	t.Helper()

	_, err := k.Verify(t.Context(), purpose, token)

	return err == nil
}

// encrypt encrypts plaintext with k for purpose, failing the test on an error.
func encrypt(t *testing.T, k *crypt.Keyring, plaintext string) []byte {
	t.Helper()

	value, err := k.Encrypt(t.Context(), purpose, []byte(plaintext))
	require.NoError(t, err)

	return value
}

// sign signs payload with k for purpose with no expiry, failing the test on an error.
func sign(t *testing.T, k *crypt.Keyring, payload string) string {
	t.Helper()

	token, err := k.Sign(t.Context(), purpose, []byte(payload), 0)
	require.NoError(t, err)

	return token
}

func TestNewWithoutKeys(t *testing.T) {
	_, err := crypt.New(crypt.Params{Logger: slog.New(slog.DiscardHandler)})

	require.ErrorIs(t, err, crypt.ErrNoKeys)
}

func TestNewShortLiteral(t *testing.T) {
	_, err := crypt.New(crypt.Params{
		Config: crypt.Config{Keys: literals(key("a"), "sixteen-byte-key")},
		Logger: slog.New(slog.DiscardHandler),
	})

	require.ErrorIs(t, err, crypt.ErrShortKey)
	assert.ErrorContains(t, err, "key 1")
}

func TestNewShortFile(t *testing.T) {
	file, _ := keyFile(t, "sixteen-byte-key")

	_, err := crypt.New(crypt.Params{
		Config: crypt.Config{Keys: []configvalue.Bytes{file}},
		Logger: slog.New(slog.DiscardHandler),
	})

	require.ErrorIs(t, err, crypt.ErrShortKey)
	assert.ErrorContains(t, err, "key 0")
}

func TestNewUnreadableFile(t *testing.T) {
	var missing configvalue.Bytes

	require.NoError(t, missing.UnmarshalText([]byte("file://"+t.TempDir()+"/missing")))

	_, err := crypt.New(crypt.Params{
		Config: crypt.Config{Keys: []configvalue.Bytes{missing}},
		Logger: slog.New(slog.DiscardHandler),
	})

	require.Error(t, err)
}

func TestRotatedKeyFilePickedUp(t *testing.T) {
	file, path := keyFile(t, key("a"))
	k := reloading(t, slog.New(slog.DiscardHandler), file)

	writeKey(t, path, key("b"))

	value := encrypt(t, k, "secret")
	token := sign(t, k, "payload")

	assert.True(t, readable(t, newKeyring(t, key("b")), value))
	assert.False(t, readable(t, newKeyring(t, key("a")), value))
	assert.True(t, trusted(t, newKeyring(t, key("b")), token))
	assert.False(t, trusted(t, newKeyring(t, key("a")), token))
}

func TestRotatedShortKeyRejected(t *testing.T) {
	logs := &recorder{}
	file, path := keyFile(t, key("a"))
	k := reloading(t, slog.New(logs), file)
	oldValue := encrypt(t, k, "secret")
	oldToken := sign(t, k, "payload")

	writeKey(t, path, "sixteen-byte-key")

	assert.True(t, readable(t, k, oldValue))
	assert.True(t, trusted(t, k, oldToken))
	assert.True(t, readable(t, newKeyring(t, key("a")), encrypt(t, k, "secret")))
	assert.True(t, trusted(t, newKeyring(t, key("a")), sign(t, k, "payload")))

	errs := logs.errorsAt(slog.LevelWarn)

	require.Len(t, errs, 1)
	assert.ErrorIs(t, errs[0], crypt.ErrShortKey)
}

func TestEncryptionAndSigningKidsDiffer(t *testing.T) {
	k := newKeyring(t, key("a"))

	encryptKid := header(t, string(encrypt(t, k, "secret")))["kid"]
	signKid := header(t, sign(t, k, "payload"))["kid"]

	assert.NotEmpty(t, encryptKid)
	assert.NotEmpty(t, signKid)
	assert.NotEqual(t, encryptKid, signKid)
}

func TestKidsAreThumbprintsOfDerivedKeys(t *testing.T) {
	k := newKeyring(t, key("a"))
	_, encryptKid := derived(t, key("a"), infoEncrypt)
	_, signKid := derived(t, key("a"), infoSign)

	assert.Equal(t, encryptKid, header(t, string(encrypt(t, k, "secret")))["kid"])
	assert.Equal(t, signKid, header(t, sign(t, k, "payload"))["kid"])
}

func TestNewEmptyKeyEntry(t *testing.T) {
	_, err := crypt.New(crypt.Params{
		Config: crypt.Config{Keys: []configvalue.Bytes{{}}},
		Logger: slog.New(slog.DiscardHandler),
	})

	require.ErrorIs(t, err, configvalue.ErrUnset)
}
