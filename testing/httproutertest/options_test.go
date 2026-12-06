package httproutertest_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/testing/httproutertest"
)

func TestWithHeaderAndWithAccept(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	rec := env.Do(t, http.MethodGet, "/note", nil,
		httproutertest.WithHeader("Authorization", "Bearer token"),
		httproutertest.WithAccept("application/json"),
	)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "Bearer token", rec.Header().Get("X-Authorization"), "the handler sees the header")
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))

	rec = env.Do(t, http.MethodGet, "/note", nil)

	assert.Equal(t, testType, rec.Header().Get("Content-Type"), "without Accept the server's default applies")
}

func TestWithCookie(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	s := inspected(t, env, nil, httproutertest.WithCookie(&http.Cookie{Name: "session", Value: "abc"}))

	assert.Equal(t, "abc", s.Cookie)
}

func TestWithHeaderSetsTheHost(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	s := inspected(t, env, nil, httproutertest.WithHeader("Host", "api.test"))

	assert.Equal(t, "api.test", s.Host, "the handler reads the host from the request, not its headers")
}

func TestWithContentType(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	assert.Equal(t, "text/csv", inspected(t, env, "a,b", httproutertest.WithContentType("text/csv")).ContentType)
}

func TestWithRemoteAddr(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	assert.Equal(t, "192.0.2.1:1234", inspected(t, env, nil).RemoteAddr, "httptest's address by default")
	assert.Equal(t, "198.51.100.9:4321",
		inspected(t, env, nil, httproutertest.WithRemoteAddr("198.51.100.9:4321")).RemoteAddr)
}
