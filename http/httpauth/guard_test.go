package httpauth_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpauth"
	"go.saifmahmud.name/pkg/http/httpproblem"
)

// openapiGuard has the method set httpopenapi's Guard interface declares, so a drift on httpauth's side fails here.
type openapiGuard interface {
	Middleware() echo.MiddlewareFunc
	SecuritySchemes() map[string]json.RawMessage
	Optional() bool
}

var (
	_ openapiGuard            = (*httpauth.Guard[principal])(nil)
	_ httpproblem.StatusCoder = (*httpauth.UnauthenticatedError)(nil)
	_ httpproblem.Titler      = (*httpauth.UnauthenticatedError)(nil)
	_ httpproblem.Headerer    = (*httpauth.UnauthenticatedError)(nil)
)

// problem decodes rec's body as a problem, requiring its content type.
func problem(t *testing.T, rec *httptest.ResponseRecorder) httpproblem.Details {
	t.Helper()

	require.Equal(t, httpproblem.ContentType, rec.Header().Get("Content-Type"))

	var d httpproblem.Details

	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &d))

	return d
}

func TestRequiredGuardRefusesARequestWithoutAToken(t *testing.T) {
	t.Parallel()

	for name, authorization := range map[string]string{
		"no header":      "",
		"another scheme": "Basic dXNlcjpwYXNz",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newServer(
				httpauth.Required[principal](&stub{prefix: "tok_", value: principal{UserID: 42}}).Middleware(),
			)

			rec := s.get(t, authorization)

			assert.Equal(t, http.StatusUnauthorized, rec.Code)
			assert.Equal(t, []string{"Bearer"}, rec.Header().Values("WWW-Authenticate"))

			d := problem(t, rec)
			assert.Equal(t, http.StatusUnauthorized, d.Status)
			assert.Equal(t, "Unauthorized", d.Title)
			assert.Empty(t, d.Detail)
			assert.Zero(t, s.handled.Load(), "the handler doesn't run")
		})
	}
}

func TestRequiredGuardMatchesTheSchemeIgnoringCase(t *testing.T) {
	t.Parallel()

	s := newServer(httpauth.Required[principal](&stub{prefix: "tok_", value: principal{UserID: 42}}).Middleware())

	rec := s.get(t, "bearer tok_1")

	require.Equal(t, http.StatusNoContent, rec.Code)

	got, ok := s.principal()
	assert.True(t, ok)
	assert.Equal(t, principal{UserID: 42}, got)
}

func TestMissingTokenErrorMatchesErrMissingToken(t *testing.T) {
	t.Parallel()

	mw := httpauth.Required[principal]().Middleware()(func(c *echo.Context) error {
		return c.NoContent(http.StatusNoContent)
	})

	c := echo.New().NewContext(
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil),
		httptest.NewRecorder(),
	)

	err := mw(c)

	require.ErrorIs(t, err, httpauth.ErrMissingToken)
	require.NotErrorIs(t, err, httpauth.ErrInvalidToken)

	refused, ok := errors.AsType[*httpauth.UnauthenticatedError](err)
	require.True(t, ok, "the middleware returns an *UnauthenticatedError")
	assert.Equal(t, http.StatusUnauthorized, refused.StatusCode())
	assert.Equal(t, http.Header{"Www-Authenticate": {"Bearer"}}, refused.Header())
}

func TestOptionalGuardLetsARequestWithoutATokenThrough(t *testing.T) {
	t.Parallel()

	for name, authorization := range map[string]string{
		"no header":      "",
		"another scheme": "Basic dXNlcjpwYXNz",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newServer(httpauth.Optional[principal](&stub{prefix: "tok_"}).Middleware())

			require.Equal(t, http.StatusNoContent, s.get(t, authorization).Code)

			_, ok := s.principal()
			assert.False(t, ok, "the handler finds no principal")
		})
	}
}

func TestOptionalGuardRefusesAnInvalidToken(t *testing.T) {
	t.Parallel()

	s := newServer(httpauth.Optional[principal](&stub{prefix: "tok_"}).Middleware())

	rec := s.get(t, "Bearer unmatched")

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, []string{`Bearer error="invalid_token"`}, rec.Header().Values("WWW-Authenticate"))
	assert.Zero(t, s.handled.Load())
}

func TestOptionalGuardPassesAValidToken(t *testing.T) {
	t.Parallel()

	s := newServer(httpauth.Optional[principal](&stub{prefix: "tok_", value: principal{UserID: 7}}).Middleware())

	require.Equal(t, http.StatusNoContent, s.get(t, "Bearer tok_1").Code)

	got, ok := s.principal()
	assert.True(t, ok)
	assert.Equal(t, principal{UserID: 7}, got)
}

func TestEveryInvalidTokenGetsTheSameRefusal(t *testing.T) {
	t.Parallel()

	revoked := &stub{prefix: "revoked_", err: fmt.Errorf("%w: revoked", httpauth.ErrInvalidToken)}
	expired := &stub{prefix: "expired_", err: httpauth.ErrInvalidToken}
	talkative := &stub{prefix: "talkative_", err: &talkativeError{}}
	s := newServer(httpauth.Required[principal](revoked, expired, talkative).Middleware())

	var first *httptest.ResponseRecorder

	for _, authorization := range []string{
		"Bearer",
		"Bearer ",
		"Bearer unmatched",
		"Bearer revoked_1",
		"Bearer expired_1",
		"Bearer talkative_1",
	} {
		rec := s.get(t, authorization)

		assert.Equal(t, http.StatusUnauthorized, rec.Code, authorization)
		assert.Equal(t, []string{`Bearer error="invalid_token"`}, rec.Header().Values("WWW-Authenticate"),
			authorization)
		assert.Empty(t, problem(t, rec).Detail, authorization)

		if first == nil {
			first = rec

			continue
		}

		assert.Equal(t, first.Header(), rec.Header(), "%q has the same headers", authorization)
		assert.Equal(t, first.Body.String(), rec.Body.String(), "%q has the same body", authorization)
	}

	assert.Zero(t, s.handled.Load())
}

// talkativeError is a refusal carrying every member a problem can have, which the client must never see.
type talkativeError struct{}

func (*talkativeError) Error() string { return "key revoked on 1 May" }

func (*talkativeError) Is(target error) bool { return target == httpauth.ErrInvalidToken }

func (*talkativeError) StatusCode() int { return http.StatusForbidden }

func (*talkativeError) Title() string { return "Revoked" }

func (*talkativeError) Detail() string { return "key revoked on 1 May" }

func (*talkativeError) Type() string { return "urn:acme:revoked" }

func (*talkativeError) Code() string { return "revoked" }

func (*talkativeError) Instance() string { return "/keys/42" }

func (*talkativeError) Extensions() map[string]any { return map[string]any{"revoked_by": "ops"} }

func (*talkativeError) Header() http.Header { return http.Header{"X-Revoked": {"1"}} }

func TestRefusalSaysWhyInItsMessage(t *testing.T) {
	t.Parallel()

	guard := httpauth.Required[principal](
		&stub{prefix: "revoked_", err: fmt.Errorf("%w: revoked", httpauth.ErrInvalidToken)},
		&stub{prefix: "plain_", err: httpauth.ErrInvalidToken},
		&stub{prefix: "talkative_", err: &talkativeError{}},
	)

	for authorization, want := range map[string]string{
		"":                   "missing bearer token",
		"Bearer":             "invalid bearer token: empty",
		"Bearer other_1":     "invalid bearer token: no authenticator takes it",
		"Bearer revoked_1":   "invalid bearer token: revoked",
		"Bearer plain_1":     "invalid bearer token",
		"Bearer talkative_1": "key revoked on 1 May",
	} {
		t.Run(authorization, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			req.Header.Set(echo.HeaderAuthorization, authorization)

			err := guard.Middleware()(func(c *echo.Context) error {
				return c.NoContent(http.StatusNoContent)
			})(echo.New().NewContext(req, httptest.NewRecorder()))

			require.EqualError(t, err, want)

			_, leaks := errors.AsType[*talkativeError](err)
			assert.False(t, leaks, "the cause isn't in the chain, where a problem would take its members")
		})
	}
}

func TestTokenGoesToTheFirstAuthenticatorThatMatchesIt(t *testing.T) {
	t.Parallel()

	broad := &stub{prefix: "tok_", value: principal{UserID: 1}}
	narrow := &stub{prefix: "tok_admin_", value: principal{UserID: 2}}
	other := &stub{prefix: "key_", value: principal{UserID: 3}}
	s := newServer(httpauth.Required[principal](broad, narrow, other).Middleware())

	require.Equal(t, http.StatusNoContent, s.get(t, "Bearer tok_admin_1").Code)

	got, _ := s.principal()
	assert.Equal(t, principal{UserID: 1}, got, "the first authenticator that matches decides")
	assert.Equal(t, int32(1), broad.calls.Load())
	assert.Zero(t, narrow.calls.Load(), "a later match is never asked")

	require.Equal(t, http.StatusNoContent, s.get(t, "Bearer key_1").Code)

	got, _ = s.principal()
	assert.Equal(t, principal{UserID: 3}, got)
	assert.Equal(t, int32(1), broad.calls.Load(), "an authenticator that doesn't match is never asked")
}

func TestFailureToCheckATokenIsNeitherARefusalNorAPass(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		err    error
		status int
	}{
		{"connection error", errors.New("dial tcp 127.0.0.1:5432: connection refused"), http.StatusInternalServerError},
		{"suspended account", &statusError{status: http.StatusForbidden}, http.StatusForbidden},
		{"refused", fmt.Errorf("lookup: %w", httpauth.ErrInvalidToken), http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newServer(httpauth.Required[principal](&stub{prefix: "tok_", err: tc.err}).Middleware())

			rec := s.get(t, "Bearer tok_1")

			assert.Equal(t, tc.status, rec.Code)
			assert.Zero(t, s.handled.Load(), "the handler doesn't run")

			if tc.status == http.StatusUnauthorized {
				assert.Equal(t, []string{`Bearer error="invalid_token"`}, rec.Header().Values("WWW-Authenticate"))
			} else {
				assert.Empty(t, rec.Header().Values("WWW-Authenticate"), "a failure isn't a refusal")
			}
		})
	}
}

func TestGuardDescribesItself(t *testing.T) {
	t.Parallel()

	a, b := &stub{prefix: "a"}, &stub{prefix: "b"}

	required := httpauth.Required[principal](a, b)
	assert.False(t, required.Optional())
	assert.Equal(t, map[string]json.RawMessage{
		"stub.a": json.RawMessage(`{"type":"http","scheme":"bearer"}`),
		"stub.b": json.RawMessage(`{"type":"http","scheme":"bearer"}`),
	}, required.SecuritySchemes())

	optional := httpauth.Optional[principal](a)
	assert.True(t, optional.Optional())
	assert.Len(t, optional.SecuritySchemes(), 1)
}
