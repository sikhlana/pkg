package jwt_test

import (
	"errors"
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
		Leeway:    30 * time.Second,
	}
}

func TestValidIssuerPassesValidation(t *testing.T) {
	t.Parallel()

	zeroLeeway := validIssuer()
	zeroLeeway.Leeway = 0

	require.NoError(t, configvalidator.Validate(&jwt.Config{Issuers: map[string]jwt.IssuerConfig{
		"auth":     validIssuer(),
		"services": zeroLeeway,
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
		{"issuers.auth.leeway", func(c *jwt.IssuerConfig) { c.Leeway = -time.Second }},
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
