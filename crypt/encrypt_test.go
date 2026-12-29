package crypt_test

import (
	"strings"
	"testing"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwe"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/crypt"
)

// forgeJWE encrypts plaintext as a compact JWE under k's derived encryption key, with alg, enc and the protected
// headers given, as only the holder of k could, plus kid and pur.
func forgeJWE(t *testing.T, k string, alg jwa.KeyEncryptionAlgorithm, enc jwa.ContentEncryptionAlgorithm,
	extra map[string]any, options ...jwe.EncryptOption,
) []byte {
	t.Helper()

	sub, kid := derived(t, k, infoEncrypt)
	headers := jwe.NewHeaders()

	require.NoError(t, headers.Set(jwe.KeyIDKey, kid))
	require.NoError(t, headers.Set("pur", purpose))

	for name, v := range extra {
		require.NoError(t, headers.Set(name, v))
	}

	options = append(options,
		jwe.WithKey(alg, sub),
		jwe.WithContentEncryption(enc),
		jwe.WithProtectedHeaders(headers),
		jwe.WithCompact(),
	)

	value, err := jwe.Encrypt([]byte("secret"), options...)
	require.NoError(t, err)

	return value
}

func TestEncryptRoundTrip(t *testing.T) {
	k := newKeyring(t, key("a"))

	opened, err := k.Decrypt(t.Context(), purpose, encrypt(t, k, "secret"))
	require.NoError(t, err)

	assert.Equal(t, []byte("secret"), opened.Value)
	assert.False(t, opened.Previous)
}

func TestEncryptHeaders(t *testing.T) {
	k := newKeyring(t, key("a"))
	_, kid := derived(t, key("a"), infoEncrypt)

	assert.Equal(t, map[string]any{"alg": "A256KW", "enc": "A256GCM", "kid": kid, "pur": purpose},
		header(t, string(encrypt(t, k, "secret"))))
}

func TestEncryptEmptyPlaintext(t *testing.T) {
	k := newKeyring(t, key("a"))

	opened, err := k.Decrypt(t.Context(), purpose, encrypt(t, k, ""))
	require.NoError(t, err)

	assert.Empty(t, opened.Value)
}

func TestDecryptAnotherPurpose(t *testing.T) {
	k := newKeyring(t, key("a"))

	value, err := k.Encrypt(t.Context(), "github-token", []byte("secret"))
	require.NoError(t, err)

	_, err = k.Decrypt(t.Context(), "slack-token", value)

	require.ErrorIs(t, err, crypt.ErrInvalid)
}

func TestDecryptChangedByte(t *testing.T) {
	k := newKeyring(t, key("a"))
	parts := strings.Split(string(encrypt(t, k, "a longer secret, so the ciphertext has a middle")), ".")

	for i, part := range parts {
		changed := append([]string{}, parts...)
		changed[i] = flip(part, len(part)/2)

		_, err := k.Decrypt(t.Context(), purpose, []byte(strings.Join(changed, ".")))

		assert.ErrorIs(t, err, crypt.ErrInvalid, "segment %d", i)
	}
}

func TestDecryptChangedLastCharacter(t *testing.T) {
	k := newKeyring(t, key("a"))

	// The ciphertext's last character carries only data after 12 bytes, and spare bits after 13 and 14.
	for _, plaintext := range []string{"twelve bytes", "thirteen byte", "fourteen bytes"} {
		value := encrypt(t, k, plaintext)

		for i := range strings.Split(string(value), ".") {
			for _, changed := range changedLast(string(value), i) {
				_, err := k.Decrypt(t.Context(), purpose, []byte(changed))

				require.ErrorIs(t, err, crypt.ErrInvalid, "%q, segment %d", plaintext, i)
			}
		}
	}
}

func TestDecryptUnknownKid(t *testing.T) {
	value := encrypt(t, newKeyring(t, key("b")), "secret")

	_, err := newKeyring(t, key("a")).Decrypt(t.Context(), purpose, value)

	require.ErrorIs(t, err, crypt.ErrInvalid)
}

func TestDecryptMalformed(t *testing.T) {
	k := newKeyring(t, key("a"))

	for _, value := range []string{"", "not a jwe", "a.b.c.d.e", "{}", `{"protected":"x"}`} {
		_, err := k.Decrypt(t.Context(), purpose, []byte(value))

		assert.ErrorIs(t, err, crypt.ErrInvalid, value)
	}
}

func TestDecryptForgedControl(t *testing.T) {
	// A JWE built outside the package with the headers Encrypt sets decrypts, so the rejections below are the headers'.
	value := forgeJWE(t, key("a"), jwa.A256KW(), jwa.A256GCM(), nil)

	opened, err := newKeyring(t, key("a")).Decrypt(t.Context(), purpose, value)
	require.NoError(t, err)

	assert.Equal(t, []byte("secret"), opened.Value)
}

func TestDecryptAnotherContentEncryption(t *testing.T) {
	value := forgeJWE(t, key("a"), jwa.A256KW(), jwa.A128CBC_HS256(), nil)

	_, err := newKeyring(t, key("a")).Decrypt(t.Context(), purpose, value)

	require.ErrorIs(t, err, crypt.ErrInvalid)
}

func TestDecryptDirect(t *testing.T) {
	value := forgeJWE(t, key("a"), jwa.DIRECT(), jwa.A256GCM(), nil)

	_, err := newKeyring(t, key("a")).Decrypt(t.Context(), purpose, value)

	require.ErrorIs(t, err, crypt.ErrInvalid)
}

func TestDecryptCompressed(t *testing.T) {
	value := forgeJWE(t, key("a"), jwa.A256KW(), jwa.A256GCM(), nil, jwe.WithCompress(jwa.Deflate()))

	require.Equal(t, "DEF", header(t, string(value))["zip"])

	_, err := newKeyring(t, key("a")).Decrypt(t.Context(), purpose, value)

	require.ErrorIs(t, err, crypt.ErrInvalid)
}

func TestDecryptCritical(t *testing.T) {
	value := forgeJWE(t, key("a"), jwa.A256KW(), jwa.A256GCM(), map[string]any{"crit": []string{"pur"}})

	require.Contains(t, header(t, string(value)), "crit")

	_, err := newKeyring(t, key("a")).Decrypt(t.Context(), purpose, value)

	require.ErrorIs(t, err, crypt.ErrInvalid)
}

func TestDecryptExtraHeader(t *testing.T) {
	value := forgeJWE(t, key("a"), jwa.A256KW(), jwa.A256GCM(), map[string]any{"cty": "text/plain"})

	_, err := newKeyring(t, key("a")).Decrypt(t.Context(), purpose, value)

	require.ErrorIs(t, err, crypt.ErrInvalid)
}

func TestEncryptTwiceDiffers(t *testing.T) {
	k := newKeyring(t, key("a"))

	first := encrypt(t, k, "secret")
	second := encrypt(t, k, "secret")

	assert.NotEqual(t, first, second)
}

func TestDecryptPreviousKey(t *testing.T) {
	value := encrypt(t, newKeyring(t, key("a")), "secret")

	opened, err := newKeyring(t, key("b"), key("a")).Decrypt(t.Context(), purpose, value)
	require.NoError(t, err)

	assert.Equal(t, []byte("secret"), opened.Value)
	assert.True(t, opened.Previous)
}

func TestDecryptRemovedKey(t *testing.T) {
	value := encrypt(t, newKeyring(t, key("a")), "secret")

	_, err := newKeyring(t, key("b")).Decrypt(t.Context(), purpose, value)

	require.ErrorIs(t, err, crypt.ErrInvalid)
}

func TestDecryptToken(t *testing.T) {
	k := newKeyring(t, key("a"))

	_, err := k.Decrypt(t.Context(), purpose, []byte(sign(t, k, "payload")))

	require.ErrorIs(t, err, crypt.ErrInvalid)
}
