package jwt_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httpauth"
	"go.saifmahmud.name/pkg/http/httpauth/jwt"
)

// keyOwners is the app's keys table, by hash.
type keyOwners map[httpauth.KeyHash]principal

// byKeyHash looks a key up by its hash, refusing an unknown one.
func (k keyOwners) byKeyHash(_ context.Context, h httpauth.KeyHash) (principal, error) {
	p, ok := k[h]

	if !ok {
		return principal{}, httpauth.ErrInvalidToken
	}

	return p, nil
}

// apiHandler stands in for a handler guarding its routes with access keys and the issuer auth's JWTs.
type apiHandler struct {
	guard *httpauth.Guard[principal]
}

// apiHandlerParams is newAPIHandler's input.
type apiHandlerParams struct {
	fx.In

	Verifiers *jwt.Verifiers
	Format    httpauth.KeyFormat
	Keys      keyOwners
}

// newAPIHandler asks for the auth verifier while the graph is built, as a handler's constructor does.
func newAPIHandler(p apiHandlerParams) (*apiHandler, error) {
	v, err := p.Verifiers.Verifier("auth")
	if err != nil {
		return nil, err
	}

	return &apiHandler{
		guard: httpauth.Required(httpauth.Keys(p.Format, p.Keys.byKeyHash), jwt.Claims[principal](v)),
	}, nil
}

func TestModuleKeysAndJWTsOnOneRoute(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	signing := newKey(t, jwa.ES256(), "k1", true)
	p.publish(t, signing.key)

	format, err := httpauth.NewKeyFormat("acme_pat")
	require.NoError(t, err)

	key := format.Generate()
	transport := &counting{}

	var (
		h         *apiHandler
		verifiers *jwt.Verifiers
	)

	app := fxtest.New(t,
		jwt.Module,
		jwt.DeclareIssuer("auth", jwt.IssuerSettings{}),
		jwt.WithHTTPClient(&http.Client{Transport: transport, Timeout: time.Second}),
		fx.Supply(
			jwt.Config{Issuers: map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}},
			format,
			keyOwners{key.Hash: {Subject: "key-owner"}},
		),
		fx.Provide(newAPIHandler),
		fx.Populate(&h, &verifiers),
	)

	require.ErrorIs(t, verifiers.Ready(t.Context()), jwt.ErrUnavailable, "nothing is fetched before the app starts")

	app.RequireStart()
	defer app.RequireStop()

	require.Eventually(t, func() bool { return verifiers.Ready(t.Context()) == nil }, 5*time.Second,
		5*time.Millisecond)
	assert.Positive(t, transport.requests.Load(), "the JWKS is fetched through the supplied client")

	s := newServer(h.guard.Middleware())

	require.Equal(t, http.StatusNoContent, s.get(t, key.Token).Code)
	assert.Equal(t, &principal{Subject: "key-owner"}, s.seen.Load(), "the key authenticator's principal")

	require.Equal(t, http.StatusNoContent, s.get(t, signing.sign(t, claims(iss, "sites-api", time.Hour))).Code)
	assert.Equal(t, &principal{Subject: "user-42"}, s.seen.Load(), "the verifier's principal")
}

// verifierAsker stands in for a handler asking for the verifier of one issuer in its constructor.
func verifierAsker(name string) fx.Option {
	return fx.Invoke(func(v *jwt.Verifiers) error {
		_, err := v.Verifier(name)

		return err
	})
}

// startErr builds an app of the Module, opts and an auth entry, and returns why it failed to build or start.
func startErr(t *testing.T, issuers map[string]jwt.IssuerConfig, opts ...fx.Option) error {
	t.Helper()

	app := fx.New(append([]fx.Option{
		fx.NopLogger,
		jwt.Module,
		fx.Supply(jwt.Config{Issuers: issuers}),
	}, opts...)...)

	if err := app.Err(); err != nil {
		return err
	}

	err := app.Start(t.Context())
	if err == nil {
		require.NoError(t, app.Stop(t.Context()))
	}

	return err
}

func TestModuleMisspeltEntryFailsStartup(t *testing.T) {
	t.Parallel()

	p := newProvider(t)

	err := startErr(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss), "auht": issuer(p, iss)},
		jwt.DeclareIssuer("auth", jwt.IssuerSettings{}))

	require.ErrorIs(t, err, jwt.ErrUndeclared)
	require.ErrorContains(t, err, "issuers.auht")
	require.ErrorContains(t, err, "declared: auth")
}

func TestModuleUnconfiguredIssuerFailsStartup(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	issuers := map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}
	declare := fx.Options(
		jwt.DeclareIssuer("auth", jwt.IssuerSettings{}),
		jwt.DeclareIssuer("partner", jwt.IssuerSettings{}),
	)

	for name, opts := range map[string][]fx.Option{
		"no handler":                   {declare},
		"a handler asking for auth":    {declare, verifierAsker("auth")},
		"a handler asking for partner": {declare, verifierAsker("partner")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := startErr(t, issuers, opts...)

			require.ErrorIs(t, err, jwt.ErrUnconfiguredIssuer)
			require.ErrorContains(t, err, `"partner"`)
		})
	}
}

func TestModuleUndeclaredVerifierFailsStartup(t *testing.T) {
	t.Parallel()

	p := newProvider(t)

	err := startErr(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)},
		jwt.DeclareIssuer("auth", jwt.IssuerSettings{}),
		verifierAsker("partner"))

	require.ErrorIs(t, err, jwt.ErrUndeclared)
	require.ErrorContains(t, err, `"partner"`)
}

func TestModuleIssuerNamesFollowTheNameRule(t *testing.T) {
	t.Parallel()

	p := newProvider(t)

	for name, opts := range map[string][]fx.Option{
		"a capital in a declaration": {jwt.DeclareIssuer("Auth", jwt.IssuerSettings{})},
		"a dot in a declaration":     {jwt.DeclareIssuer("auth.v2", jwt.IssuerSettings{})},
		"a capital when asking": {
			jwt.DeclareIssuer("auth", jwt.IssuerSettings{}),
			verifierAsker("Auth"),
		},
		"a dot when asking, before the declaration": {
			jwt.DeclareIssuer("auth", jwt.IssuerSettings{}),
			verifierAsker("partner.v2"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := startErr(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}, opts...)

			require.ErrorIs(t, err, jwt.ErrInvalidName)
			assert.NotErrorIs(t, err, jwt.ErrUndeclared)
		})
	}
}

func TestModuleIssuerDeclaredTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	p := newProvider(t)

	err := startErr(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)},
		jwt.DeclareIssuer("auth", jwt.IssuerSettings{}),
		jwt.DeclareIssuer("auth", jwt.IssuerSettings{Leeway: time.Minute}))

	require.ErrorIs(t, err, jwt.ErrDuplicateIssuer)
	require.ErrorContains(t, err, `"auth"`)
}

func TestModuleIssuerDeclaredTwiceAlikeFailsStartup(t *testing.T) {
	t.Parallel()

	p := newProvider(t)

	err := startErr(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)},
		jwt.DeclareIssuer("auth", jwt.IssuerSettings{Leeway: time.Minute}),
		jwt.DeclareIssuer("auth", jwt.IssuerSettings{Leeway: time.Minute}))

	require.ErrorIs(t, err, jwt.ErrDuplicateIssuer)
}

func TestModuleDeclaredLeewayReachesTheVerifier(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	signing := newKey(t, jwa.ES256(), "k1", true)
	p.publish(t, signing.key)

	var (
		v         *jwt.Verifier
		verifiers *jwt.Verifiers
	)

	app := fxtest.New(t,
		jwt.Module,
		jwt.DeclareIssuer("auth", jwt.IssuerSettings{Leeway: 30 * time.Second}),
		fx.Supply(jwt.Config{Issuers: map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}}),
		fx.Invoke(func(vs *jwt.Verifiers) error {
			auth, err := vs.Verifier("auth")
			verifiers, v = vs, auth

			return err
		}),
	)

	app.RequireStart()
	defer app.RequireStop()

	require.Eventually(t, func() bool { return verifiers.Ready(t.Context()) == nil }, 5*time.Second,
		5*time.Millisecond)

	s := newServer(httpauth.Required(jwt.Claims[principal](v)).Middleware())

	assert.Equal(t, http.StatusNoContent, s.get(t, signing.sign(t, claims(iss, "sites-api", -10*time.Second))).Code,
		"expired within the leeway")
	assert.Equal(t, http.StatusUnauthorized, s.get(t, signing.sign(t, claims(iss, "sites-api", -time.Minute))).Code,
		"expired past the leeway")
}
