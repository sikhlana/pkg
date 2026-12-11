package crypt_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/crypt"
)

// account is the typed tests' value.
type account struct {
	Login string   `json:"login"`
	Token string   `json:"token"`
	Repos []string `json:"repos"`
}

// accountV2 is account after gaining a field.
type accountV2 struct {
	Login string   `json:"login"`
	Token string   `json:"token"`
	Repos []string `json:"repos"`
	Scope string   `json:"scope"`
}

// sample is the account the typed tests encrypt and sign.
var sample = account{Login: "octocat", Token: "ghp_secret", Repos: []string{"hello-world"}}

func TestEncryptValueRoundTrip(t *testing.T) {
	k := newKeyring(t, key("a"))

	value, err := crypt.EncryptValue(t.Context(), k, purpose, sample)
	require.NoError(t, err)

	opened, err := crypt.DecryptValue[account](t.Context(), k, purpose, value)
	require.NoError(t, err)

	assert.Equal(t, sample, opened.Value)
	assert.False(t, opened.Previous)
}

func TestSignValueRoundTrip(t *testing.T) {
	k := newKeyring(t, key("a"))

	token, err := crypt.SignValue(t.Context(), k, purpose, sample, time.Hour)
	require.NoError(t, err)

	opened, err := crypt.VerifyValue[account](t.Context(), k, purpose, token)
	require.NoError(t, err)

	assert.Equal(t, sample, opened.Value)
}

func TestDecryptValueGainedField(t *testing.T) {
	k := newKeyring(t, key("a"))

	value, err := crypt.EncryptValue(t.Context(), k, purpose, sample)
	require.NoError(t, err)

	opened, err := crypt.DecryptValue[accountV2](t.Context(), k, purpose, value)
	require.NoError(t, err)

	assert.Equal(t, accountV2{Login: sample.Login, Token: sample.Token, Repos: sample.Repos}, opened.Value)
}

func TestDecryptValueLostField(t *testing.T) {
	k := newKeyring(t, key("a"))

	value, err := crypt.EncryptValue(t.Context(), k, purpose, accountV2{Login: "octocat", Scope: "repo"})
	require.NoError(t, err)

	opened, err := crypt.DecryptValue[account](t.Context(), k, purpose, value)
	require.NoError(t, err)

	assert.Equal(t, account{Login: "octocat"}, opened.Value)
}

func TestDecryptValueAnotherShape(t *testing.T) {
	k := newKeyring(t, key("a"))

	value, err := crypt.EncryptValue(t.Context(), k, purpose, "a string")
	require.NoError(t, err)

	_, err = crypt.DecryptValue[account](t.Context(), k, purpose, value)

	require.ErrorIs(t, err, crypt.ErrDecode)
}

func TestVerifyValueAnotherShape(t *testing.T) {
	k := newKeyring(t, key("a"))

	token, err := crypt.SignValue(t.Context(), k, purpose, "a string", 0)
	require.NoError(t, err)

	_, err = crypt.VerifyValue[account](t.Context(), k, purpose, token)

	require.ErrorIs(t, err, crypt.ErrDecode)
}

func TestDecryptValuePreviousKey(t *testing.T) {
	value, err := crypt.EncryptValue(t.Context(), newKeyring(t, key("a")), purpose, sample)
	require.NoError(t, err)

	opened, err := crypt.DecryptValue[account](t.Context(), newKeyring(t, key("b"), key("a")), purpose, value)
	require.NoError(t, err)

	assert.Equal(t, sample, opened.Value)
	assert.True(t, opened.Previous)
}

func TestVerifyValuePreviousKey(t *testing.T) {
	token, err := crypt.SignValue(t.Context(), newKeyring(t, key("a")), purpose, sample, 0)
	require.NoError(t, err)

	opened, err := crypt.VerifyValue[account](t.Context(), newKeyring(t, key("b"), key("a")), purpose, token)
	require.NoError(t, err)

	assert.Equal(t, sample, opened.Value)
	assert.True(t, opened.Previous)
}

func TestTypedFailuresPassThrough(t *testing.T) {
	k := newKeyring(t, key("a"))

	value, err := crypt.EncryptValue(t.Context(), k, "github-token", sample)
	require.NoError(t, err)

	_, err = crypt.DecryptValue[account](t.Context(), k, "slack-token", value)
	require.ErrorIs(t, err, crypt.ErrInvalid)

	c := withClock(k)

	token, err := crypt.SignValue(t.Context(), k, purpose, sample, time.Second)
	require.NoError(t, err)

	c.Advance(2 * time.Second)

	_, err = crypt.VerifyValue[account](t.Context(), k, purpose, token)
	require.ErrorIs(t, err, crypt.ErrExpired)
}

func TestEncodeFailure(t *testing.T) {
	k := newKeyring(t, key("a"))

	_, err := crypt.EncryptValue(t.Context(), k, purpose, make(chan int))
	require.Error(t, err)
	require.NotErrorIs(t, err, crypt.ErrDecode)

	_, err = crypt.SignValue(t.Context(), k, purpose, make(chan int), 0)
	require.Error(t, err)
	require.NotErrorIs(t, err, crypt.ErrDecode)
}

func TestPurposeRequired(t *testing.T) {
	k := newKeyring(t, key("a"))
	value := encrypt(t, k, "secret")
	token := sign(t, k, "payload")

	operations := map[string]func() error{
		"Encrypt": func() error {
			_, err := k.Encrypt(t.Context(), "", []byte("secret"))

			return err
		},
		"Decrypt": func() error {
			_, err := k.Decrypt(t.Context(), "", value)

			return err
		},
		"Sign": func() error {
			_, err := k.Sign(t.Context(), "", []byte("payload"), time.Hour)

			return err
		},
		"Verify": func() error {
			_, err := k.Verify(t.Context(), "", token)

			return err
		},
		"EncryptValue": func() error {
			_, err := crypt.EncryptValue(t.Context(), k, "", sample)

			return err
		},
		"DecryptValue": func() error {
			_, err := crypt.DecryptValue[account](t.Context(), k, "", value)

			return err
		},
		"SignValue": func() error {
			_, err := crypt.SignValue(t.Context(), k, "", sample, time.Hour)

			return err
		},
		"VerifyValue": func() error {
			_, err := crypt.VerifyValue[account](t.Context(), k, "", token)

			return err
		},
	}

	for name, op := range operations {
		t.Run(name, func(t *testing.T) {
			assert.ErrorIs(t, op(), crypt.ErrInvalidPurpose)
		})
	}
}

func TestEncryptValueEmptyPurposeSkipsEncoding(t *testing.T) {
	k := newKeyring(t, key("a"))

	_, err := crypt.EncryptValue(t.Context(), k, "", make(chan int))
	require.ErrorIs(t, err, crypt.ErrInvalidPurpose)

	_, err = crypt.SignValue(t.Context(), k, "", make(chan int), 0)
	require.ErrorIs(t, err, crypt.ErrInvalidPurpose)
}

func TestSignValueNegativeLifetime(t *testing.T) {
	k := newKeyring(t, key("a"))

	token, err := crypt.SignValue(t.Context(), k, purpose, sample, -time.Hour)

	require.ErrorIs(t, err, crypt.ErrNegativeLifetime)
	assert.Empty(t, token)

	_, err = crypt.SignValue(t.Context(), k, purpose, make(chan int), -time.Hour)

	require.ErrorIs(t, err, crypt.ErrNegativeLifetime)
}

func TestDecryptValueNullIsZero(t *testing.T) {
	k := newKeyring(t, key("a"))

	opened, err := crypt.DecryptValue[account](t.Context(), k, purpose, encrypt(t, k, "null"))
	require.NoError(t, err)

	assert.Equal(t, account{}, opened.Value)
}
