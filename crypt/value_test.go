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

	value, err := k.EncryptValue(t.Context(), purpose, sample)
	require.NoError(t, err)

	opened, err := k.DecryptValue[account](t.Context(), purpose, value)
	require.NoError(t, err)

	assert.Equal(t, sample, opened.Value)
	assert.False(t, opened.Previous)
}

func TestSignValueRoundTrip(t *testing.T) {
	k := newKeyring(t, key("a"))

	token, err := k.SignValue(t.Context(), purpose, sample, time.Hour)
	require.NoError(t, err)

	opened, err := k.VerifyValue[account](t.Context(), purpose, token)
	require.NoError(t, err)

	assert.Equal(t, sample, opened.Value)
}

func TestDecryptValueGainedField(t *testing.T) {
	k := newKeyring(t, key("a"))

	value, err := k.EncryptValue(t.Context(), purpose, sample)
	require.NoError(t, err)

	opened, err := k.DecryptValue[accountV2](t.Context(), purpose, value)
	require.NoError(t, err)

	assert.Equal(t, accountV2{Login: sample.Login, Token: sample.Token, Repos: sample.Repos}, opened.Value)
}

func TestDecryptValueLostField(t *testing.T) {
	k := newKeyring(t, key("a"))

	value, err := k.EncryptValue(t.Context(), purpose, accountV2{Login: "octocat", Scope: "repo"})
	require.NoError(t, err)

	opened, err := k.DecryptValue[account](t.Context(), purpose, value)
	require.NoError(t, err)

	assert.Equal(t, account{Login: "octocat"}, opened.Value)
}

func TestDecryptValueAnotherShape(t *testing.T) {
	k := newKeyring(t, key("a"))

	value, err := k.EncryptValue(t.Context(), purpose, "a string")
	require.NoError(t, err)

	_, err = k.DecryptValue[account](t.Context(), purpose, value)

	require.ErrorIs(t, err, crypt.ErrDecode)
}

func TestVerifyValueAnotherShape(t *testing.T) {
	k := newKeyring(t, key("a"))

	token, err := k.SignValue(t.Context(), purpose, "a string", 0)
	require.NoError(t, err)

	_, err = k.VerifyValue[account](t.Context(), purpose, token)

	require.ErrorIs(t, err, crypt.ErrDecode)
}

func TestDecryptValuePreviousKey(t *testing.T) {
	value, err := newKeyring(t, key("a")).EncryptValue(t.Context(), purpose, sample)
	require.NoError(t, err)

	opened, err := newKeyring(t, key("b"), key("a")).DecryptValue[account](t.Context(), purpose, value)
	require.NoError(t, err)

	assert.Equal(t, sample, opened.Value)
	assert.True(t, opened.Previous)
}

func TestVerifyValuePreviousKey(t *testing.T) {
	token, err := newKeyring(t, key("a")).SignValue(t.Context(), purpose, sample, 0)
	require.NoError(t, err)

	opened, err := newKeyring(t, key("b"), key("a")).VerifyValue[account](t.Context(), purpose, token)
	require.NoError(t, err)

	assert.Equal(t, sample, opened.Value)
	assert.True(t, opened.Previous)
}

func TestTypedFailuresPassThrough(t *testing.T) {
	k := newKeyring(t, key("a"))

	value, err := k.EncryptValue(t.Context(), "github-token", sample)
	require.NoError(t, err)

	_, err = k.DecryptValue[account](t.Context(), "slack-token", value)
	require.ErrorIs(t, err, crypt.ErrInvalid)

	c := withClock(k)

	token, err := k.SignValue(t.Context(), purpose, sample, time.Second)
	require.NoError(t, err)

	c.Advance(2 * time.Second)

	_, err = k.VerifyValue[account](t.Context(), purpose, token)
	require.ErrorIs(t, err, crypt.ErrExpired)
}

func TestEncodeFailure(t *testing.T) {
	k := newKeyring(t, key("a"))

	_, err := k.EncryptValue(t.Context(), purpose, make(chan int))
	require.Error(t, err)
	require.NotErrorIs(t, err, crypt.ErrDecode)

	_, err = k.SignValue(t.Context(), purpose, make(chan int), 0)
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
			_, err := k.EncryptValue(t.Context(), "", sample)

			return err
		},
		"DecryptValue": func() error {
			_, err := k.DecryptValue[account](t.Context(), "", value)

			return err
		},
		"SignValue": func() error {
			_, err := k.SignValue(t.Context(), "", sample, time.Hour)

			return err
		},
		"VerifyValue": func() error {
			_, err := k.VerifyValue[account](t.Context(), "", token)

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

	_, err := k.EncryptValue(t.Context(), "", make(chan int))
	require.ErrorIs(t, err, crypt.ErrInvalidPurpose)

	_, err = k.SignValue(t.Context(), "", make(chan int), 0)
	require.ErrorIs(t, err, crypt.ErrInvalidPurpose)
}

func TestSignValueNegativeLifetime(t *testing.T) {
	k := newKeyring(t, key("a"))

	token, err := k.SignValue(t.Context(), purpose, sample, -time.Hour)

	require.ErrorIs(t, err, crypt.ErrNegativeLifetime)
	assert.Empty(t, token)

	_, err = k.SignValue(t.Context(), purpose, make(chan int), -time.Hour)

	require.ErrorIs(t, err, crypt.ErrNegativeLifetime)
}

func TestDecryptValueNullIsZero(t *testing.T) {
	k := newKeyring(t, key("a"))

	opened, err := k.DecryptValue[account](t.Context(), purpose, encrypt(t, k, "null"))
	require.NoError(t, err)

	assert.Equal(t, account{}, opened.Value)
}
