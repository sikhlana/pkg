package crypt_test

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/crypt"
)

// forgeJWS signs claims as a compact JWS under k's derived signing key with alg and the protected headers given, as
// only the holder of k could, plus kid and typ JWT.
func forgeJWS(t *testing.T, k string, alg jwa.SignatureAlgorithm, claims map[string]any, extra map[string]any) string {
	t.Helper()

	sub, kid := derived(t, k, infoSign)
	headers := jws.NewHeaders()

	require.NoError(t, headers.Set(jws.KeyIDKey, kid))
	require.NoError(t, headers.Set(jws.TypeKey, "JWT"))

	for name, v := range extra {
		require.NoError(t, headers.Set(name, v))
	}

	payload, err := json.Marshal(claims)
	require.NoError(t, err)

	token, err := jws.Sign(payload, jws.WithKey(alg, sub, jws.WithProtectedHeaders(headers)))
	require.NoError(t, err)

	return string(token)
}

// claims returns the claims Sign makes for the payload "payload" and purpose, with no expiry.
func claims() map[string]any {
	return map[string]any{"aud": []string{purpose}, "dat": base64.StdEncoding.EncodeToString([]byte("payload"))}
}

// verify verifies token with k for purpose.
func verify(t *testing.T, k *crypt.Keyring, purpose, token string) (crypt.Opened[[]byte], error) {
	t.Helper()

	return k.Verify(t.Context(), purpose, token)
}

func TestSignValid(t *testing.T) {
	k := newKeyring(t, key("a"))
	withClock(k)

	token, err := k.Sign(t.Context(), "password-reset", []byte("user-42"), time.Hour)
	require.NoError(t, err)

	opened, err := verify(t, k, "password-reset", token)
	require.NoError(t, err)

	assert.Equal(t, []byte("user-42"), opened.Value)
	assert.False(t, opened.Previous)
}

func TestSignClaims(t *testing.T) {
	k := newKeyring(t, key("a"))
	c := withClock(k)

	c.Advance(300 * time.Millisecond)

	token, err := k.Sign(t.Context(), "password-reset", []byte("user-42"), time.Hour)
	require.NoError(t, err)

	_, kid := derived(t, key("a"), infoSign)

	assert.Equal(t, map[string]any{"alg": "HS256", "kid": kid, "typ": "JWT"}, header(t, token))

	parts := strings.Split(token, ".")
	require.Len(t, parts, 3)

	// exp is the time plus the ttl rounded up to the whole second; no iat or nbf.
	assert.Equal(t, map[string]any{
		"aud": []any{"password-reset"},
		"exp": float64(c.Now().Add(time.Hour).Truncate(time.Second).Add(time.Second).Unix()),
		"dat": base64.StdEncoding.EncodeToString([]byte("user-42")),
	}, decoded(t, parts[1]))
}

func TestSignWithoutExpiryHasNoExp(t *testing.T) {
	k := newKeyring(t, key("a"))

	parts := strings.Split(sign(t, k, "payload"), ".")
	require.Len(t, parts, 3)

	assert.NotContains(t, decoded(t, parts[1]), "exp")
}

func TestVerifyExpired(t *testing.T) {
	k := newKeyring(t, key("a"))
	c := withClock(k)

	token, err := k.Sign(t.Context(), "password-reset", []byte("user-42"), time.Second)
	require.NoError(t, err)

	c.Advance(2 * time.Second)

	_, err = verify(t, k, "password-reset", token)

	require.ErrorIs(t, err, crypt.ErrExpired)
}

func TestVerifyAnotherPurpose(t *testing.T) {
	k := newKeyring(t, key("a"))

	token, err := k.Sign(t.Context(), "password-reset", []byte("user-42"), time.Hour)
	require.NoError(t, err)

	_, err = verify(t, k, "email-verify", token)

	require.ErrorIs(t, err, crypt.ErrInvalid)
}

func TestVerifyExpiredForAnotherPurpose(t *testing.T) {
	k := newKeyring(t, key("a"))
	c := withClock(k)

	token, err := k.Sign(t.Context(), "password-reset", []byte("user-42"), time.Second)
	require.NoError(t, err)

	c.Advance(2 * time.Second)

	_, err = verify(t, k, "email-verify", token)

	require.ErrorIs(t, err, crypt.ErrInvalid)
	assert.NotErrorIs(t, err, crypt.ErrExpired)
}

func TestVerifyWithoutExpiryADayLater(t *testing.T) {
	k := newKeyring(t, key("a"))
	c := withClock(k)
	token := sign(t, k, "payload")

	c.Advance(24 * time.Hour)

	opened, err := verify(t, k, purpose, token)
	require.NoError(t, err)

	assert.Equal(t, []byte("payload"), opened.Value)
}

func TestVerifyChangedToken(t *testing.T) {
	k := newKeyring(t, key("a"))
	parts := strings.Split(sign(t, k, "a longer payload, so the claims have a middle"), ".")

	for i, part := range parts {
		changed := append([]string{}, parts...)
		changed[i] = flip(part, len(part)/2)

		_, err := verify(t, k, purpose, strings.Join(changed, "."))

		assert.ErrorIs(t, err, crypt.ErrInvalid, "segment %d", i)
	}
}

func TestVerifyChangedLastCharacter(t *testing.T) {
	k := newKeyring(t, key("a"))

	// The payloads' lengths differ, so between them the claims' last character has spare bits and only data.
	for _, payload := range []string{"user-42", "user-42000"} {
		token := sign(t, k, payload)

		for i := range strings.Split(token, ".") {
			for _, changed := range changedLast(token, i) {
				_, err := verify(t, k, purpose, changed)

				require.ErrorIs(t, err, crypt.ErrInvalid, "%q, segment %d", payload, i)
			}
		}
	}
}

func TestVerifyMalformed(t *testing.T) {
	k := newKeyring(t, key("a"))

	for _, token := range []string{"", "not a token", "a.b.c", "{}", `{"payload":"x"}`} {
		_, err := verify(t, k, purpose, token)

		assert.ErrorIs(t, err, crypt.ErrInvalid, token)
	}
}

func TestVerifyForgedControl(t *testing.T) {
	// A JWS built outside the package with the headers Sign sets verifies, so the rejections below are the headers'.
	token := forgeJWS(t, key("a"), jwa.HS256(), claims(), nil)

	opened, err := verify(t, newKeyring(t, key("a")), purpose, token)
	require.NoError(t, err)

	assert.Equal(t, []byte("payload"), opened.Value)
}

func TestVerifyAlgNone(t *testing.T) {
	_, kid := derived(t, key("a"), infoSign)
	token := segment(t, map[string]any{"alg": "none", "kid": kid, "typ": "JWT"}) + "." +
		segment(t, claims()) + "."

	_, err := verify(t, newKeyring(t, key("a")), purpose, token)

	require.ErrorIs(t, err, crypt.ErrInvalid)
}

func TestVerifyHS512(t *testing.T) {
	token := forgeJWS(t, key("a"), jwa.HS512(), claims(), nil)

	_, err := verify(t, newKeyring(t, key("a")), purpose, token)

	require.ErrorIs(t, err, crypt.ErrInvalid)
}

func TestVerifyCritical(t *testing.T) {
	token := forgeJWS(t, key("a"), jwa.HS256(), claims(), map[string]any{"crit": []string{"exp"}})

	require.Contains(t, header(t, token), "crit")

	_, err := verify(t, newKeyring(t, key("a")), purpose, token)

	require.ErrorIs(t, err, crypt.ErrInvalid)
}

func TestVerifyUnknownKid(t *testing.T) {
	token := sign(t, newKeyring(t, key("b")), "payload")

	_, err := verify(t, newKeyring(t, key("a")), purpose, token)

	require.ErrorIs(t, err, crypt.ErrInvalid)
}

func TestVerifyPreviousKey(t *testing.T) {
	token := sign(t, newKeyring(t, key("a")), "payload")

	opened, err := verify(t, newKeyring(t, key("b"), key("a")), purpose, token)
	require.NoError(t, err)

	assert.Equal(t, []byte("payload"), opened.Value)
	assert.True(t, opened.Previous)
}

func TestVerifyRemovedKey(t *testing.T) {
	token := sign(t, newKeyring(t, key("a")), "payload")

	_, err := verify(t, newKeyring(t, key("b")), purpose, token)

	require.ErrorIs(t, err, crypt.ErrInvalid)
}

func TestVerifyEncryptedValue(t *testing.T) {
	k := newKeyring(t, key("a"))

	_, err := verify(t, k, purpose, string(encrypt(t, k, "secret")))

	require.ErrorIs(t, err, crypt.ErrInvalid)
}

func TestVerifyEmptyPayload(t *testing.T) {
	k := newKeyring(t, key("a"))

	opened, err := verify(t, k, purpose, sign(t, k, ""))
	require.NoError(t, err)

	assert.Empty(t, opened.Value)
}

func TestSignNegativeLifetime(t *testing.T) {
	k := newKeyring(t, key("a"))

	token, err := k.Sign(t.Context(), purpose, []byte("payload"), -time.Hour)

	require.ErrorIs(t, err, crypt.ErrNegativeLifetime)
	assert.Empty(t, token)
}

func TestSignOneNanosecondExpires(t *testing.T) {
	k := newKeyring(t, key("a"))
	c := withClock(k)

	token, err := k.Sign(t.Context(), purpose, []byte("payload"), time.Nanosecond)
	require.NoError(t, err)

	c.Advance(2 * time.Second)

	_, err = verify(t, k, purpose, token)

	require.ErrorIs(t, err, crypt.ErrExpired)
}
