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

func TestModuleUnknownIssuerFailsStartup(t *testing.T) {
	t.Parallel()

	format, err := httpauth.NewKeyFormat("acme_pat")
	require.NoError(t, err)

	err = fx.New(fx.NopLogger,
		jwt.Module,
		fx.Supply(jwt.Config{Issuers: map[string]jwt.IssuerConfig{}}, format, keyOwners{}),
		fx.Provide(newAPIHandler),
		fx.Invoke(func(*apiHandler) {}),
	).Err()

	require.ErrorIs(t, err, jwt.ErrUnknownIssuer)
}
