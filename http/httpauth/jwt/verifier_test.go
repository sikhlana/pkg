package jwt_test

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpauth"
	"go.saifmahmud.name/pkg/http/httpauth/jwt"
)

// started returns the verifier of the issuer auth at p, declared with leeway, in an app that has started and is ready.
func started(t *testing.T, p *provider, leeway time.Duration) *jwt.Verifier {
	t.Helper()

	a := newDeclaredApp(t,
		map[string]jwt.IssuerConfig{"auth": issuer(p, iss)},
		map[string]jwt.IssuerSettings{"auth": {Leeway: leeway}},
		fast(), nil)
	v := a.verifier(t, "auth")

	a.start(t)
	a.ready(t)

	return v
}

// refused asserts rec is the refusal of an invalid token.
func refused(t *testing.T, rec *httptest.ResponseRecorder, msgAndArgs ...any) {
	t.Helper()

	assert.Equal(t, http.StatusUnauthorized, rec.Code, msgAndArgs...)
	assert.Equal(t, []string{`Bearer error="invalid_token"`}, rec.Header().Values("WWW-Authenticate"), msgAndArgs...)
}

// hmacToken returns claims signed with HS256 under secret, naming kid.
func hmacToken(t *testing.T, claims map[string]any, secret []byte, kid string) string {
	t.Helper()

	payload, err := json.Marshal(claims)
	require.NoError(t, err)

	headers := jws.NewHeaders()
	require.NoError(t, headers.Set(jws.KeyIDKey, kid))

	token, err := jws.Sign(payload, jws.WithKey(jwa.HS256(), secret, jws.WithProtectedHeaders(headers)))
	require.NoError(t, err)

	return string(token)
}

// unsigned returns claims as a token with alg none naming kid.
func unsigned(t *testing.T, claims map[string]any, kid string) string {
	t.Helper()

	header, err := json.Marshal(map[string]string{"alg": "none", "kid": kid, "typ": "JWT"})
	require.NoError(t, err)

	payload, err := json.Marshal(claims)
	require.NoError(t, err)

	return base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload) + "."
}

// withPayload returns token with claims as its payload, keeping the header and signature it has.
func withPayload(t *testing.T, token string, claims map[string]any) string {
	t.Helper()

	payload, err := json.Marshal(claims)
	require.NoError(t, err)

	segments := strings.Split(token, ".")
	require.Len(t, segments, 3)

	segments[1] = base64.RawURLEncoding.EncodeToString(payload)

	return strings.Join(segments, ".")
}

func TestJWTVerifiesOnlyAgainstAnAsymmetricKeyFromItsIssuer(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	rsaKey := newKey(t, jwa.RS256(), "rsa", false)
	stated := newKey(t, jwa.RS256(), "rsa-stated", true)
	es256 := newKey(t, jwa.ES256(), "ec", true)

	secret := []byte("a shared secret no JWKS should publish, 32 bytes+")
	oct, err := jwk.Import(secret)
	require.NoError(t, err)
	require.NoError(t, oct.Set(jwk.KeyIDKey, "hmac"))

	for _, k := range []jwk.Key{rsaKey.key, stated.key, es256.key, oct} {
		p.publish(t, k)
	}

	v := started(t, p, 0)
	s := newServer(httpauth.Required(jwt.Claims[principal](v)).Middleware())
	valid := claims(iss, "sites-api", time.Hour)

	require.Equal(t, http.StatusNoContent, s.get(t, es256.sign(t, valid)).Code, "a valid ES256 token")
	assert.Equal(t, &principal{Subject: "user-42"}, s.seen.Load())
	assert.Equal(t, http.StatusNoContent, s.get(t, rsaKey.sign(t, valid)).Code, "an RS256 key stating no alg")

	der, err := x509.MarshalPKIXPublicKey(&rsaKey.raw.(*rsa.PrivateKey).PublicKey)
	require.NoError(t, err)

	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	otherEC, otherRSA := newKey(t, jwa.ES256(), "ec", true), newKey(t, jwa.RS256(), "rsa", false)
	before := p.fetches.Load()

	for name, token := range map[string]string{
		"HS256 under the RSA public key's PEM": hmacToken(t, valid, pemBytes, "rsa"),
		"HS256 under the RSA public key's DER": hmacToken(t, valid, der, "rsa"),
		"HS256 under a JWKS's symmetric key":   hmacToken(t, valid, secret, "hmac"),
		"an alg other than the key's own":      signer{key: stated.key, raw: stated.raw, alg: jwa.PS256()}.sign(t, valid),
		"an unsigned token":                    unsigned(t, valid, "ec"),
		"a token without a key ID":             es256.signWithKeyID(t, valid, ""),
		"another EC key under a published ID":  otherEC.sign(t, valid),
		"another RSA key under a published ID": otherRSA.sign(t, valid),
		"a payload changed after signing":      withPayload(t, es256.sign(t, claims(iss, "sites-api", time.Minute)), valid),
	} {
		refused(t, s.get(t, token), name)
	}

	assert.Equal(t, before, p.fetches.Load(), "no token here forces a refresh")
}

func TestRegisteredClaimsAreCheckedBeforeConsumerCode(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	key := newKey(t, jwa.ES256(), "k1", true)
	p.publish(t, key.key)

	v := started(t, p, 30*time.Second)

	var resolved atomic.Int32

	s := newServer(httpauth.Required(jwt.Resolve(v, func(_ context.Context, c principal) (principal, error) {
		resolved.Add(1)

		return c, nil
	})).Middleware())

	notBefore := func(nbf time.Duration) map[string]any {
		c := claims(iss, "sites-api", time.Hour)
		c["nbf"] = time.Now().Add(nbf).Unix()

		return c
	}

	noExpiry := claims(iss, "sites-api", time.Hour)
	delete(noExpiry, "exp")

	for name, c := range map[string]map[string]any{
		"another service's audience": claims(iss, "billing-api", time.Hour),
		"expired past the leeway":    claims(iss, "sites-api", -time.Minute),
		"not yet valid":              notBefore(time.Minute),
		"no expiry":                  noExpiry,
	} {
		refused(t, s.get(t, key.sign(t, c)), name)
	}

	assert.Zero(t, resolved.Load(), "the resolver isn't called")

	for name, c := range map[string]map[string]any{
		"expired within the leeway":     claims(iss, "sites-api", -10*time.Second),
		"not before, within the leeway": notBefore(10 * time.Second),
		"one of several audiences":      {"iss": iss, "aud": []string{"billing-api", "sites-api"}, "exp": time.Now().Add(time.Hour).Unix()},
	} {
		assert.Equal(t, http.StatusNoContent, s.get(t, key.sign(t, c)).Code, name)
	}
}

// tokenClaims is the claims type a resolver turns into the principal.
type tokenClaims struct {
	Subject string `json:"sub"`
}

// accounts resolves a token's subject to its account, as a consumer's resolver loads a user.
type accounts struct {
	suspended string
}

// FromClaims returns the account of c's subject, a 403 for a suspended one and a refusal for an unknown one.
func (a *accounts) FromClaims(_ context.Context, c tokenClaims) (principal, error) {
	switch c.Subject {
	case a.suspended:
		return principal{}, &statusError{status: http.StatusForbidden}
	case "user-42":
		return principal{Subject: "account-42"}, nil
	default:
		return principal{}, fmt.Errorf("%w: no account %s", httpauth.ErrInvalidToken, c.Subject)
	}
}

// statusError is an error carrying its own status, as a resolver's refusal of a suspended account does.
type statusError struct {
	status int
}

func (e *statusError) Error() string { return http.StatusText(e.status) }

func (e *statusError) StatusCode() int { return e.status }

func TestClaimsReachTheConsumersType(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	key := newKey(t, jwa.ES256(), "k1", true)
	p.publish(t, key.key)

	v := started(t, p, 0)

	t.Run("claims decode into the principal", func(t *testing.T) {
		t.Parallel()

		s := newServer(httpauth.Required(jwt.Claims[principal](v)).Middleware())

		c := claims(iss, "sites-api", time.Hour)
		c["role"] = "admin"

		require.Equal(t, http.StatusNoContent, s.get(t, key.sign(t, c)).Code)
		assert.Equal(t, &principal{Subject: "user-42"}, s.seen.Load(), "unknown members are ignored")
	})

	t.Run("a resolver loads the account", func(t *testing.T) {
		t.Parallel()

		s := newServer(httpauth.Required(jwt.Resolve(v, (&accounts{}).FromClaims)).Middleware())

		require.Equal(t, http.StatusNoContent, s.get(t, key.sign(t, claims(iss, "sites-api", time.Hour))).Code)
		assert.Equal(t, &principal{Subject: "account-42"}, s.seen.Load())
	})

	t.Run("the resolver's own status", func(t *testing.T) {
		t.Parallel()

		s := newServer(httpauth.Required(jwt.Resolve(v, (&accounts{suspended: "user-42"}).FromClaims)).Middleware())

		assert.Equal(t, http.StatusForbidden, s.get(t, key.sign(t, claims(iss, "sites-api", time.Hour))).Code)
	})

	t.Run("the resolver refuses", func(t *testing.T) {
		t.Parallel()

		s := newServer(httpauth.Required(jwt.Resolve(v, (&accounts{}).FromClaims)).Middleware())

		c := claims(iss, "sites-api", time.Hour)
		c["sub"] = "user-7"

		refused(t, s.get(t, key.sign(t, c)))
	})
}

func TestTwoIssuersOnOneGuard(t *testing.T) {
	t.Parallel()

	users, services := newProvider(t), newProvider(t)
	// Both issuers name their key k1, so only the issuer's own JWKS can tell the two apart.
	userKey, serviceKey := newKey(t, jwa.ES256(), "k1", true), newKey(t, jwa.ES256(), "k1", true)
	users.publish(t, userKey.key)
	services.publish(t, serviceKey.key)

	a := newApp(t, map[string]jwt.IssuerConfig{
		"users":    issuer(users, "https://users.example.com"),
		"services": issuer(services, "https://services.example.com"),
	}, fast(), nil)

	byIssuer := func(name string) func(context.Context, tokenClaims) (principal, error) {
		return func(_ context.Context, c tokenClaims) (principal, error) {
			return principal{Subject: name + ":" + c.Subject}, nil
		}
	}

	s := newServer(httpauth.Required(
		jwt.Resolve(a.verifier(t, "users"), byIssuer("users")),
		jwt.Resolve(a.verifier(t, "services"), byIssuer("services")),
	).Middleware())
	usersOnly := newServer(httpauth.Required(jwt.Claims[principal](a.verifier(t, "users"))).Middleware())

	a.start(t)
	a.ready(t)

	token := serviceKey.sign(t, claims("https://services.example.com", "sites-api", time.Hour))

	require.Equal(t, http.StatusNoContent, s.get(t, token).Code)
	assert.Equal(t, &principal{Subject: "services:user-42"}, s.seen.Load(), "the services verifier handles it")

	refused(t, usersOnly.get(t, token), "an issuer the guard doesn't list")

	forged := serviceKey.sign(t, claims("https://users.example.com", "sites-api", time.Hour))

	refused(t, s.get(t, forged), "one issuer's key signing as another")
	refused(t, usersOnly.get(t, forged), "one issuer's key signing as another, on a guard of one issuer")
}

// numericSubject is a claims type whose sub doesn't match the provider's.
type numericSubject struct {
	Subject int `json:"sub"`
}

func TestRefusalNamesTheCheckThatFailed(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	key, other := newKey(t, jwa.ES256(), "k1", true), newKey(t, jwa.ES256(), "k1", true)
	p.publish(t, key.key)

	v := started(t, p, 0)
	valid := claims(iss, "sites-api", time.Hour)

	noExpiry := claims(iss, "sites-api", time.Hour)
	delete(noExpiry, "exp")

	for _, tc := range []struct {
		name  string
		token string
		want  string
	}{
		{"another service's audience", key.sign(t, claims(iss, "billing-api", time.Hour)), `"aud" not satisfied`},
		{"expired", key.sign(t, claims(iss, "sites-api", -time.Minute)), `"exp" not satisfied`},
		{"no expiry", key.sign(t, noExpiry), `"exp" is missing`},
		{"no key ID", key.signWithKeyID(t, valid, ""), "no key ID"},
		{"a key ID the JWKS lacks", key.signWithKeyID(t, valid, "k2"), "the jwks has no key with its key ID"},
		{"an alg its key doesn't suit", hmacToken(t, valid, []byte(strings.Repeat("s", 32)), "k1"), "suits its alg"},
		{"another key's signature", other.sign(t, valid), "verifying signature: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, err := jwt.Claims[principal](v).Authenticate(t.Context(), tc.token)

			require.ErrorIs(t, err, httpauth.ErrInvalidToken)
			require.ErrorContains(t, err, tc.want)
			assert.Equal(t, 1, strings.Count(err.Error(), httpauth.ErrInvalidToken.Error()), "%q repeats itself", err)

			for segment := range strings.SplitSeq(tc.token, ".") {
				assert.NotContains(t, err.Error(), segment, "the error holds none of the token")
			}
		})
	}

	_, err := jwt.Claims[numericSubject](v).Authenticate(t.Context(), key.sign(t, valid))

	require.ErrorIs(t, err, httpauth.ErrInvalidToken)
	require.ErrorContains(t, err, "decoding claims: ")
}

func TestGuardDescribesItsJWTSecurityScheme(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	a := newApp(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}, fast(), nil)

	format, err := httpauth.NewKeyFormat("acme_pat")
	require.NoError(t, err)

	keys := httpauth.Keys(format, func(context.Context, httpauth.KeyHash) (principal, error) {
		return principal{}, httpauth.ErrInvalidToken
	})

	first, second := a.verifier(t, "auth"), a.verifier(t, "auth")
	assert.Same(t, first, second, "one verifier per issuer")

	g := httpauth.Required(keys, jwt.Claims[principal](first))
	schemes := g.SecuritySchemes()

	require.Len(t, schemes, 2)
	assert.JSONEq(t, `{"type":"http","scheme":"bearer","bearerFormat":"acme_pat"}`, string(schemes["key.acme_pat"]))
	assert.JSONEq(t, `{"type":"http","scheme":"bearer","bearerFormat":"JWT"}`, string(schemes["jwt.auth"]))
	assert.False(t, g.Optional())

	both := httpauth.Optional(jwt.Claims[principal](first), jwt.Claims[principal](second)).SecuritySchemes()

	assert.Len(t, both, 1, "two handlers asking for auth share one scheme")
	assert.Contains(t, both, "jwt.auth")
}

func TestUnusedEntryIsLoggedAtWarn(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	a := newApp(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss), "partner": issuer(p, iss)}, fast(), nil)
	a.verifier(t, "auth")

	a.start(t)

	assert.Equal(t, 1, a.logs.count("level=WARN", "asked for by no handler", "issuer=partner"))
	assert.Zero(t, a.logs.count("level=WARN", "asked for by no handler", "issuer=auth"))
}

func TestNoIssuerAskedForLogsAndFetchesNothing(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	a := newApp(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}, fast(), nil)

	a.start(t)

	assert.Zero(t, a.logs.count("level=WARN"), "nothing is logged about unused entries")
	require.NoError(t, a.verifiers.Ready(t.Context()), "the readiness check passes")
	assert.Zero(t, p.fetches.Load())
}

func TestVerifierNameFailures(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	a := newApp(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}, fast(), nil)

	_, err := a.verifiers.Verifier("partner")
	require.ErrorIs(t, err, jwt.ErrUndeclared)
	require.ErrorContains(t, err, `"partner"`)
	require.ErrorContains(t, err, "declared: auth")

	for _, name := range []string{"", "bad name", "auth:primary", "Auth", "auth.v2", "partner.v2"} {
		_, err = a.verifiers.Verifier(name)
		require.ErrorIs(t, err, jwt.ErrInvalidName, "name %q", name)
		require.NotErrorIs(t, err, jwt.ErrUndeclared, "the form is checked before the declaration: %q", name)
		require.ErrorContains(t, err, fmt.Sprintf("%q", name))
	}

	a.verifier(t, "auth")
	a.start(t)

	_, err = a.verifiers.Verifier("auth")
	require.ErrorIs(t, err, jwt.ErrStarted)
}

func TestVerifierOfAnUnconfiguredIssuer(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	a := newDeclaredApp(t,
		map[string]jwt.IssuerConfig{"auth": issuer(p, iss)},
		map[string]jwt.IssuerSettings{"auth": {}, "partner": {}},
		fast(), nil)

	_, err := a.verifiers.Verifier("partner")
	require.ErrorIs(t, err, jwt.ErrUnconfiguredIssuer)
	require.ErrorContains(t, err, `"partner"`)
}

func TestConfiguredButUndeclaredIssuerIsRefused(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	a := newDeclaredApp(t,
		map[string]jwt.IssuerConfig{"auth": issuer(p, iss), "partner": issuer(p, iss)},
		map[string]jwt.IssuerSettings{"auth": {}},
		fast(), nil)

	_, err := a.verifiers.Verifier("partner")
	require.ErrorIs(t, err, jwt.ErrUndeclared)
}

func TestUndecodableClaimsAreRefused(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	key := newKey(t, jwa.ES256(), "k1", true)
	p.publish(t, key.key)

	v := started(t, p, 0)

	c := claims(iss, "sites-api", time.Hour)
	c["sub"] = 42

	_, err := jwt.Claims[principal](v).Authenticate(t.Context(), key.sign(t, c))

	require.ErrorIs(t, err, httpauth.ErrInvalidToken)
	assert.NotErrorIs(t, err, jwt.ErrUnavailable)
}
