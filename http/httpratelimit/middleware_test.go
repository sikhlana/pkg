package httpratelimit_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/http/httpproblem"
	"go.saifmahmud.name/pkg/http/httpratelimit"
	"go.saifmahmud.name/pkg/testing/cachetest"
)

// server is an Echo instance rendering errors as httpproblem does, with one route behind middleware, counting the
// requests that reach its handler.
type server struct {
	echo    *echo.Echo
	handled atomic.Int32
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

		return c.NoContent(http.StatusNoContent)
	}, mw...)

	return s
}

// get sends GET / from remote, an address with a port, on ctx.
func (s *server) get(ctx context.Context, remote string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
	req.RemoteAddr = remote
	rec := httptest.NewRecorder()

	s.echo.ServeHTTP(rec, req)

	return rec
}

// fixedKey keys every request by one key.
func fixedKey(context.Context, *http.Request) string { return "user:42" }

func TestRefusedRequest(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	login := limiter(t, a.limiters(t, httpratelimit.Config{
		Default: httpratelimit.LimitConfig{Every: 12 * time.Second, Burst: 1},
	}, "login"), "login")

	a.start(t)

	s := newServer(login.Middleware(fixedKey))

	require.Equal(t, http.StatusNoContent, s.get(t.Context(), "192.0.2.1:1234").Code)

	rec := s.get(t.Context(), "192.0.2.1:1234")

	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, int32(1), s.handled.Load(), "the handler isn't called")
	assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
	assert.Equal(t, "12", rec.Header().Get("Retry-After"))
	assert.Equal(t, "1", rec.Header().Get("X-Ratelimit-Limit"))
	assert.Equal(t, "0", rec.Header().Get("X-Ratelimit-Remaining"))

	var problem httpproblem.Details

	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
	assert.Equal(t, http.StatusTooManyRequests, problem.Status)
	assert.Equal(t, "Too Many Requests", problem.Title)
	assert.NotContains(t, problem.Detail, "ratelimit:", "the detail names nothing internal")
	assert.Equal(t, int64(1), a.decisions(t)["login/limited"])
}

func TestLimitedErrorMatchesErrLimited(t *testing.T) {
	t.Parallel()

	var err error = &httpratelimit.LimitedError{RetryAfter: time.Second}

	require.ErrorIs(t, err, httpratelimit.ErrLimited)
}

func TestRefusalReturnedByAHandler(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	login := limiter(t, a.limiters(t, httpratelimit.Config{
		Default: httpratelimit.LimitConfig{Every: time.Minute, Burst: 1},
	}, "login"), "login")

	a.start(t)

	e := echo.New()
	problems := httpproblem.NewWriter()

	e.HTTPErrorHandler = func(c *echo.Context, err error) {
		problems.WriteError(c.Response(), c.Request(), err)
	}

	e.POST("/login", func(c *echo.Context) error {
		d, err := login.Allow(c.Request().Context(), "user:42")
		if err != nil {
			return err
		}

		if !d.Allowed {
			return &httpratelimit.LimitedError{RetryAfter: 2500 * time.Millisecond}
		}

		return c.NoContent(http.StatusNoContent)
	})

	post := func() *http.Response {
		rec := httptest.NewRecorder()

		e.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/login", nil))

		res := rec.Result()

		t.Cleanup(func() { _ = res.Body.Close() })

		return res
	}

	require.Equal(t, http.StatusNoContent, post().StatusCode)

	res := post()

	assert.Equal(t, http.StatusTooManyRequests, res.StatusCode)
	assert.Equal(t, "application/problem+json", res.Header.Get("Content-Type"))
	assert.Equal(t, []string{"3"}, res.Header.Values("Retry-After"))
}

func TestMiddlewareLeavesRetryAfterToTheError(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	login := limiter(t, a.limiters(t, httpratelimit.Config{
		Default: httpratelimit.LimitConfig{Every: 12 * time.Second, Burst: 1},
	}, "login"), "login")

	a.start(t)

	mw := login.Middleware(fixedKey)(func(c *echo.Context) error { return c.NoContent(http.StatusNoContent) })
	e := echo.New()

	call := func() (*httptest.ResponseRecorder, error) {
		rec := httptest.NewRecorder()
		c := e.NewContext(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil), rec)

		return rec, mw(c)
	}

	_, err := call()
	require.NoError(t, err)

	rec, err := call()

	limited, ok := errors.AsType[*httpratelimit.LimitedError](err)
	require.True(t, ok, "the middleware returns a *LimitedError")
	assert.Equal(t, "12", limited.Header().Get("Retry-After"))
	assert.Empty(t, rec.Header().Values("Retry-After"), "the middleware sets no Retry-After itself")
	assert.Equal(t, "0", rec.Header().Get("X-Ratelimit-Remaining"))
}

func TestAllowedRequestCarriesTheHeaders(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	login := limiter(
		t,
		a.limiters(t, httpratelimit.Config{Default: httpratelimit.LimitConfig{Every: time.Minute, Burst: 5}}, "login"),
		"login",
	)

	a.start(t)

	rec := newServer(login.Middleware(fixedKey)).get(t.Context(), "192.0.2.1:1234")

	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Equal(t, "5", rec.Header().Get("X-Ratelimit-Limit"))
	assert.Equal(t, "4", rec.Header().Get("X-Ratelimit-Remaining"))
	assert.Empty(t, rec.Header().Get("Retry-After"))
}

func TestStackedLimitersSendTheInnermostHeaders(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	l := a.limiters(t, httpratelimit.Config{Limiters: map[string]httpratelimit.LimitConfig{
		"per-ip":   {Every: time.Minute, Burst: 5},
		"per-user": {Every: time.Minute, Burst: 2},
	}}, "per-ip", "per-user")
	perIP, perUser := limiter(t, l, "per-ip"), limiter(t, l, "per-user")

	a.start(t)

	s := newServer(perIP.Middleware(httpratelimit.ByClientIP), perUser.Middleware(fixedKey))

	rec := s.get(t.Context(), "192.0.2.1:1234")
	assert.Equal(t, "2", rec.Header().Get("X-Ratelimit-Limit"))
	assert.Equal(t, "1", rec.Header().Get("X-Ratelimit-Remaining"))

	s.get(t.Context(), "192.0.2.1:1234")

	rec = s.get(t.Context(), "192.0.2.1:1234")
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, "2", rec.Header().Get("X-Ratelimit-Limit"), "the refusing limiter's headers are sent")
}

func TestInnerLimiterDecidingNothingKeepsTheOuterHeaders(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	l := a.limiters(t, httpratelimit.Config{Limiters: map[string]httpratelimit.LimitConfig{
		"per-ip":   {Every: time.Minute, Burst: 5},
		"per-user": {Every: time.Minute, Burst: 2},
	}}, "per-ip", "per-user")
	perIP, perUser := limiter(t, l, "per-ip"), limiter(t, l, "per-user")

	a.start(t)

	anonymous := func(context.Context, *http.Request) string { return "" }
	rec := newServer(perIP.Middleware(httpratelimit.ByClientIP), perUser.Middleware(anonymous)).
		get(t.Context(), "192.0.2.1:1234")

	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Equal(t, "5", rec.Header().Get("X-Ratelimit-Limit"), "the outer limiter's headers stay")
	assert.Equal(t, "4", rec.Header().Get("X-Ratelimit-Remaining"))
}

func TestEmptyKeyIsNotLimited(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	login := limiter(
		t,
		a.limiters(t, httpratelimit.Config{Default: httpratelimit.LimitConfig{Every: time.Minute, Burst: 1}}, "login"),
		"login",
	)

	a.start(t)

	s := newServer(login.Middleware(func(context.Context, *http.Request) string { return "" }))

	for range 3 {
		rec := s.get(t.Context(), "192.0.2.1:1234")

		assert.Equal(t, http.StatusNoContent, rec.Code)
		assert.Empty(t, rec.Header().Get("X-Ratelimit-Limit"))
		assert.Empty(t, rec.Header().Get("X-Ratelimit-Remaining"))
	}

	assert.Equal(t, map[string]int64{"login/unlimited": 3}, a.decisions(t), "the cache isn't called")
}

func TestOneIPv6BlockSharesABucket(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	login := limiter(
		t,
		a.limiters(t, httpratelimit.Config{Default: httpratelimit.LimitConfig{Every: time.Minute, Burst: 1}}, "login"),
		"login",
	)

	a.start(t)

	s := newServer(login.Middleware(httpratelimit.ByClientIP))

	assert.Equal(t, http.StatusNoContent, s.get(t.Context(), "[2001:db8::1]:1234").Code)
	assert.Equal(t, http.StatusTooManyRequests, s.get(t.Context(), "[2001:db8::2]:1234").Code)
}

func TestIPv4MappedClientsAreCountedApart(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	login := limiter(
		t,
		a.limiters(t, httpratelimit.Config{Default: httpratelimit.LimitConfig{Every: time.Minute, Burst: 1}}, "login"),
		"login",
	)

	a.start(t)

	s := newServer(login.Middleware(httpratelimit.ByClientIP))

	assert.Equal(t, http.StatusNoContent, s.get(t.Context(), "[::ffff:203.0.113.7]:1234").Code)
	assert.Equal(t, http.StatusNoContent, s.get(t.Context(), "[::ffff:198.51.100.9]:1234").Code)
}

func TestByClientIP(t *testing.T) {
	t.Parallel()

	for remote, want := range map[string]string{
		"203.0.113.7:1234":          "203.0.113.7",
		"[::ffff:203.0.113.7]:1234": "203.0.113.7",
		"[2001:db8::1]:1234":        "2001:db8::/64",
		"[2001:db8:0:0:ffff::9]:1":  "2001:db8::/64",
		"[2001:db8:0:1::1]:1234":    "2001:db8:0:1::/64",
		"not-an-address":            "",
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		req.RemoteAddr = remote

		assert.Equal(t, want, httpratelimit.ByClientIP(t.Context(), req), "remote %s", remote)
	}
}

func TestCacheFailureLetsTheRequestThrough(t *testing.T) {
	t.Parallel()

	fake := cachetest.New(t)
	a := newApp(t, cache.NamedStore{Name: "flaky", Store: fake})
	login := limiter(t, a.limitersWith(t, httpratelimit.Settings{Store: "flaky"}, httpratelimit.Config{
		Default: httpratelimit.LimitConfig{Every: time.Minute, Burst: 2},
	}, "login"), "login")

	a.start(t)

	s := newServer(login.Middleware(fixedKey))
	errDown := errors.New("cache down")

	fake.Fail(errDown)

	for range 4 {
		rec := s.get(t.Context(), "192.0.2.1:1234")

		assert.Equal(t, http.StatusNoContent, rec.Code)
		assert.Empty(t, rec.Header().Get("X-Ratelimit-Limit"))
		assert.Empty(t, rec.Header().Get("X-Ratelimit-Remaining"))
	}

	assert.Equal(t, int32(4), s.handled.Load())
	assert.Equal(t, int64(4), a.decisions(t)["login/error"], "each failure is counted")
	assert.Equal(t, 1, strings.Count(a.logs.String(), "level=WARN"), "a run of failures is logged once")

	fake.Fail(nil)
	assert.Equal(t, http.StatusNoContent, s.get(t.Context(), "192.0.2.1:1234").Code)

	fake.Fail(errDown)
	s.get(t.Context(), "192.0.2.1:1234")
	assert.Equal(t, 2, strings.Count(a.logs.String(), "level=WARN"), "a new run of failures is logged again")
}

func TestEndedRequestIsNotLetThrough(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	login := limiter(t, a.limiters(t, httpratelimit.Config{}, "login"), "login")

	a.start(t)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	s := newServer(login.Middleware(fixedKey))
	s.get(ctx, "192.0.2.1:1234")

	assert.Zero(t, s.handled.Load())
}
