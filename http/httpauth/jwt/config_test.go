package jwt_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpauth/jwt"
)

// validIssuer returns an issuer entry that passes validation.
func validIssuer() jwt.IssuerConfig {
	return jwt.IssuerConfig{
		JWKSURL:   "https://auth.example.com/.well-known/jwks.json",
		Issuer:    "https://auth.example.com",
		Audiences: []string{"sites-api"},
	}
}

func TestValidIssuerPassesValidation(t *testing.T) {
	t.Parallel()

	require.NoError(t, configvalidator.Validate(&jwt.Config{Issuers: map[string]jwt.IssuerConfig{
		"auth":     validIssuer(),
		"services": validIssuer(),
	}}))
}

func TestInvalidIssuerFailsValidation(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		key    string
		change func(c *jwt.IssuerConfig)
	}{
		{"issuers.auth.audiences", func(c *jwt.IssuerConfig) { c.Audiences = nil }},
		{"issuers.auth.audiences", func(c *jwt.IssuerConfig) { c.Audiences = []string{} }},
		{"issuers.auth.audiences[0]", func(c *jwt.IssuerConfig) { c.Audiences = []string{""} }},
		{"issuers.auth.jwks_url", func(c *jwt.IssuerConfig) { c.JWKSURL = "" }},
		{"issuers.auth.jwks_url", func(c *jwt.IssuerConfig) { c.JWKSURL = "not a url" }},
		{"issuers.auth.issuer", func(c *jwt.IssuerConfig) { c.Issuer = "" }},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Parallel()

			issuer := validIssuer()
			tc.change(&issuer)

			err := configvalidator.Validate(&jwt.Config{Issuers: map[string]jwt.IssuerConfig{"auth": issuer}})
			require.Error(t, err)

			verr, ok := errors.AsType[*configvalidator.Error](err)
			require.True(t, ok, "got %v", err)
			assert.Equal(t, tc.key, verr.Key)
		})
	}
}

func TestLeewayIsNotOperatorConfig(t *testing.T) {
	t.Parallel()

	keys := configKeys(reflect.TypeFor[jwt.Config](), "")

	assert.ElementsMatch(t, []string{"issuers.*.jwks_url", "issuers.*.issuer", "issuers.*.audiences"}, keys)
	assert.NotContains(t, keys, "issuers.*.leeway")
}

func TestNegativeLeewayFailsAskingForTheVerifier(t *testing.T) {
	t.Parallel()

	a := newDeclaredApp(t,
		map[string]jwt.IssuerConfig{"auth": validIssuer()},
		map[string]jwt.IssuerSettings{"auth": {Leeway: -time.Second}},
		fast(), nil)

	_, err := a.verifiers.Verifier("auth")

	verr, ok := errors.AsType[*configvalidator.Error](err)
	require.True(t, ok, "got %v", err)
	assert.Equal(t, "IssuerSettings.Leeway", verr.Key)
	assert.ErrorContains(t, err, `"auth"`)
}
