package httpauth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/labstack/echo/v5"

	"go.saifmahmud.name/pkg/http/httpauth"
	"go.saifmahmud.name/pkg/http/httpproblem"
)

// server is an Echo instance rendering errors as httpproblem does, with one route behind middleware, recording the
// principal its handler read from the request's context.
type server struct {
	echo    *echo.Echo
	handled atomic.Int32

	// seen is the principal the last handled request carried, and found whether it carried one.
	seen  atomic.Pointer[principal]
	found atomic.Bool
}

// newServer returns a server whose GET / runs behind mw.
func newServer(mw ...echo.MiddlewareFunc) *server {
	s := &server{echo: echo.New()}
	problems := httpproblem.NewWriter()

	s.echo.HTTPErrorHandler = func(c *echo.Context, err error) {
		problems.WriteError(c.Response(), c.Request(), err)
	}

	s.echo.GET("/", func(c *echo.Context) error {
		s.handled.Add(1)

		p, ok := httpauth.FromContext[principal](c.Request().Context())
		s.seen.Store(&p)
		s.found.Store(ok)

		return c.NoContent(http.StatusNoContent)
	}, mw...)

	return s
}

// get sends GET / with authorization as its Authorization header, or none when it's empty.
func (s *server) get(t *testing.T, authorization string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)

	if authorization != "" {
		req.Header.Set(echo.HeaderAuthorization, authorization)
	}

	rec := httptest.NewRecorder()

	s.echo.ServeHTTP(rec, req)

	return rec
}

// principal returns the principal the last handled request carried, and whether it carried one.
func (s *server) principal() (principal, bool) {
	p := s.seen.Load()

	if p == nil {
		return principal{}, false
	}

	return *p, s.found.Load()
}

// stub is an authenticator matching tokens with its prefix, answering every one it's handed with its value or err,
// and counting the tokens it's handed.
type stub struct {
	prefix string
	value  principal
	err    error
	calls  atomic.Int32
}

func (s *stub) Matches(token string) bool {
	return strings.HasPrefix(token, s.prefix)
}

func (s *stub) Authenticate(context.Context, string) (principal, error) {
	s.calls.Add(1)

	return s.value, s.err
}

func (s *stub) SecurityScheme() (string, json.RawMessage) {
	return "stub." + s.prefix, json.RawMessage(`{"type":"http","scheme":"bearer"}`)
}

// statusError is an error carrying its own status, as a resolver's refusal of a suspended account does.
type statusError struct {
	status int
}

func (e *statusError) Error() string { return http.StatusText(e.status) }

func (e *statusError) StatusCode() int { return e.status }
