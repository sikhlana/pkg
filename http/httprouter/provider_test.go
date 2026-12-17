package httprouter_test

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver/clientip"
)

func TestProviderServesStandalone(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(router(t, plain(), get("/ping", "pong")))
	t.Cleanup(srv.Close)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/ping", nil)
	require.NoError(t, err)

	resp, err := srv.Client().Do(req)
	require.NoError(t, err)

	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "pong", string(body))
}

func TestProviderRejectsAnInvalidConfig(t *testing.T) {
	t.Parallel()

	spec := plain()
	spec.Config.CORS = httprouter.CORSConfig{Enabled: true}

	_, err := httprouter.NewProvider(httprouter.ProviderParams{})(spec, nil)

	require.ErrorIs(t, err, httprouter.ErrCORSNoOrigins)
	assert.Equal(t, map[string]error{"cors.allow_origins": httprouter.ErrCORSNoOrigins}, byKey(t, err))
}

func TestProviderRejectsAnInvalidSetting(t *testing.T) {
	t.Parallel()

	spec := plain()
	spec.BodyLimit = -1

	_, err := httprouter.NewProvider(httprouter.ProviderParams{})(spec, nil)

	rule, ok := errors.AsType[*configvalidator.RuleError](err)
	require.True(t, ok, "not a rule violation: %v", err)
	assert.Equal(t, "gte", rule.Tag)
	assert.Equal(t, map[string]error{"Settings.BodyLimit": &configvalidator.RuleError{Tag: "gte", Param: "0"}},
		byKey(t, err))
}

func TestProviderRemovesATrailingSlash(t *testing.T) {
	t.Parallel()

	w := do(router(t, plain(), get("/users", "users")), request(t, http.MethodGet, "/users/", ""))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "users", w.Body.String())
}

func TestProviderRejectsABodyOverTheLimit(t *testing.T) {
	t.Parallel()

	spec := plain()
	spec.BodyLimit = 4

	e := router(t, spec, echoBody)

	assert.Equal(t, http.StatusOK, do(e, request(t, http.MethodPost, "/echo", "1234")).Code)
	requireProblem(t, do(e, request(t, http.MethodPost, "/echo", "12345")), http.StatusRequestEntityTooLarge)
}

func TestProviderTimesOutWithA503(t *testing.T) {
	t.Parallel()

	spec := plain()
	spec.ContextTimeout = 20 * time.Millisecond

	slow := route{method: http.MethodGet, path: "/slow", h: func(c *echo.Context) error {
		<-c.Request().Context().Done()

		return c.Request().Context().Err()
	}}

	requireProblem(t, do(router(t, spec, slow), request(t, http.MethodGet, "/slow", "")), http.StatusServiceUnavailable)
}

func TestProviderRendersAndLogsAPanic(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	e := build(t, plain(), slog.New(rec), []httprouter.Handler{panicking("/boom", "boom")}, httprouter.WithName("api"))

	requireProblem(t, do(e, request(t, http.MethodGet, "/boom", "")), http.StatusInternalServerError)

	got, found := rec.panicked()
	require.True(t, found)
	assert.Equal(t, slog.LevelError, got.Level)
	assert.Equal(t, "api", got.Attrs["server"])
	assert.Equal(t, "boom", got.Attrs["error"])
	assert.Contains(t, got.Attrs["stack"], "goroutine")
}

func TestProviderWithoutANameAddsNoServerAttribute(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	e := build(t, plain(), slog.New(rec), []httprouter.Handler{panicking("/boom", "boom")})

	do(e, request(t, http.MethodGet, "/boom", ""))

	got, found := rec.panicked()
	require.True(t, found)
	assert.NotContains(t, got.Attrs, "server")
}

func TestProviderLetsAnAbortedHandlerAbort(t *testing.T) {
	t.Parallel()

	e := router(t, plain(), panicking("/abort", http.ErrAbortHandler))
	w := httptest.NewRecorder()

	assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
		e.ServeHTTP(w, request(t, http.MethodGet, "/abort", ""))
	})
	assert.False(t, w.Flushed)
	assert.Empty(t, w.Body.String())
	assert.Empty(t, w.Header().Get(echo.HeaderContentType))
}

func TestProviderRendersAnHTTPErrorsMessage(t *testing.T) {
	t.Parallel()

	e := router(t, plain(), failing("/conflict", echo.NewHTTPError(http.StatusConflict, "name taken")))

	p := requireProblem(t, do(e, request(t, http.MethodGet, "/conflict", "")), http.StatusConflict)
	assert.Equal(t, "name taken", p.Detail)
}

func TestProviderHidesAPlainErrorsMessage(t *testing.T) {
	t.Parallel()

	e := router(t, plain(), failing("/fail", errors.New("db password rejected")))

	w := do(e, request(t, http.MethodGet, "/fail", ""))
	requireProblem(t, w, http.StatusInternalServerError)
	assert.NotContains(t, w.Body.String(), "db password rejected")
}

func TestProviderRendersAnUnknownRouteAsNotFound(t *testing.T) {
	t.Parallel()

	requireProblem(t, do(router(t, plain(), get("/x", "x")), request(t, http.MethodGet, "/y", "")), http.StatusNotFound)
}

// served returns req carrying the resolver an httpserver server trusting p would put on its context.
func served(t *testing.T, req *http.Request, p clientip.TrustedProxies) *http.Request {
	t.Helper()

	r, err := clientip.New(p)
	require.NoError(t, err)

	return req.WithContext(clientip.NewContext(req.Context(), r))
}

func TestProviderRealIPIgnoresAForgedHeader(t *testing.T) {
	t.Parallel()

	e := router(t, plain(), realIP())

	forged := func() *http.Request {
		req := request(t, http.MethodGet, "/ip", "")
		req.RemoteAddr = "10.0.0.5:4321"
		req.Header.Set(echo.HeaderXForwardedFor, "203.0.113.9")
		req.Header.Set(echo.HeaderXRealIP, "203.0.113.9")

		return req
	}

	assert.Equal(t, "10.0.0.5", do(e, served(t, forged(), clientip.TrustedProxies{})).Body.String())
	assert.Equal(t, "10.0.0.5", do(e, forged()).Body.String(), "no resolver on the context")
}

func TestProviderRealIPBehindATrustedProxy(t *testing.T) {
	t.Parallel()

	req := request(t, http.MethodGet, "/ip", "")
	req.RemoteAddr = "172.68.1.1:443"
	req.Header.Set(echo.HeaderXForwardedFor, "6.6.6.6, 203.0.113.7")

	w := do(router(t, plain(), realIP()), served(t, req, clientip.TrustedProxies{Cloudflare: true}))

	assert.Equal(t, "203.0.113.7", w.Body.String())
}

func TestProviderRealIPOutsideHTTPServer(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(router(t, plain(), realIP()))
	t.Cleanup(srv.Close)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/ip", nil)
	require.NoError(t, err)

	req.Header.Set(echo.HeaderXForwardedFor, "203.0.113.9")

	resp, err := srv.Client().Do(req)
	require.NoError(t, err)

	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	assert.Equal(t, "127.0.0.1", string(body))
}

func TestProviderAnswersAllowedOrigins(t *testing.T) {
	t.Parallel()

	spec := plain()
	spec.Config.CORS = httprouter.CORSConfig{Enabled: true, AllowOrigins: []string{"https://app.example.com"}}

	e := router(t, spec, route{method: http.MethodPost, path: "/x", h: text("x")})

	allowed := do(e, preflight(t, "/x", "https://app.example.com"))
	assert.Equal(t, http.StatusNoContent, allowed.Code)
	assert.Equal(t, "https://app.example.com", allowed.Header().Get(echo.HeaderAccessControlAllowOrigin))

	refused := do(e, preflight(t, "/x", "https://evil.example.com"))
	assert.Empty(t, refused.Header().Get(echo.HeaderAccessControlAllowOrigin))
}

func TestProviderRejectsAStateChangingRequestWithoutACSRFToken(t *testing.T) {
	t.Parallel()

	spec := plain()
	spec.CSRF = httprouter.CSRFSettings{Enabled: true}

	var calls atomic.Int32

	e := router(t, spec, route{method: http.MethodPost, path: "/x", h: func(c *echo.Context) error {
		calls.Add(1)

		return c.NoContent(http.StatusOK)
	}})

	requireProblem(t, do(e, request(t, http.MethodPost, "/x", "")), http.StatusBadRequest)

	wrong := request(t, http.MethodPost, "/x", "")
	wrong.AddCookie(&http.Cookie{Name: "_csrf", Value: "the-cookie-token"})
	wrong.Header.Set(echo.HeaderXCSRFToken, "another-token")

	requireProblem(t, do(e, wrong), http.StatusForbidden)

	right := request(t, http.MethodPost, "/x", "")
	right.AddCookie(&http.Cookie{Name: "_csrf", Value: "the-cookie-token"})
	right.Header.Set(echo.HeaderXCSRFToken, "the-cookie-token")

	assert.Equal(t, http.StatusOK, do(e, right).Code)
	assert.Equal(t, int32(1), calls.Load())
}

// usersA and usersB are distinct Handler types that both register GET /users.
type (
	usersA struct{}
	usersB struct{}
)

func (usersA) Register(g *echo.Group) {
	g.GET("/users", text("a"))
}

func (usersB) Register(g *echo.Group) {
	g.GET("/users", text("b"))
}

// broken is a Handler whose Register fails with a runtime error unrelated to routing: it writes to its nil map. A nil
// dereference would be the obvious bug, but on darwin/arm64 a nil-pointer fault has hung the process instead of
// panicking, so the test would never finish there.
type broken struct {
	registered map[string]bool
}

func (b broken) Register(g *echo.Group) {
	b.registered["/x"] = true

	g.GET("/x", text("unreachable"))
}

// pointerHandler is a Handler with a pointer receiver, for a nil pointer behind the interface.
type pointerHandler struct{}

func (*pointerHandler) Register(g *echo.Group) {
	g.GET("/pointer", text("pointer"))
}

func TestHandlerMiddlewareStaysOnItsRoutes(t *testing.T) {
	t.Parallel()

	x := get("/x", "x")
	x.mws = []echo.MiddlewareFunc{mark("x")}

	e := router(t, plain(), x, get("/y", "y"))

	assert.Equal(t, []string{"x"}, do(e, request(t, http.MethodGet, "/x", "")).Header().Values("X-Handler"))
	assert.Empty(t, do(e, request(t, http.MethodGet, "/y", "")).Header().Values("X-Handler"))
}

func TestHandlerMiddlewareDoesntRunOnAnUnknownPath(t *testing.T) {
	t.Parallel()

	x := get("/x", "x")
	x.mws = []echo.MiddlewareFunc{mark("x")}

	w := do(router(t, plain(), x), request(t, http.MethodGet, "/nowhere", ""))

	requireProblem(t, w, http.StatusNotFound)
	assert.Empty(t, w.Header().Values("X-Handler"))
}

func TestHandlerMiddlewareOfTwoHandlersStaysApart(t *testing.T) {
	t.Parallel()

	x := get("/x", "x")
	x.mws = []echo.MiddlewareFunc{mark("x")}

	y := get("/y", "y")
	y.mws = []echo.MiddlewareFunc{mark("y")}

	e := router(t, plain(), x, y)

	assert.Equal(t, []string{"x"}, do(e, request(t, http.MethodGet, "/x", "")).Header().Values("X-Handler"))
	assert.Equal(t, []string{"y"}, do(e, request(t, http.MethodGet, "/y", "")).Header().Values("X-Handler"))
}

func TestHandlerMiddlewareLeavesTheStandardStackAlone(t *testing.T) {
	t.Parallel()

	x := get("/x", "x")
	x.mws = []echo.MiddlewareFunc{mark("x")}

	rec := newRecorder()
	e := build(t, plain(), slog.New(rec), []httprouter.Handler{x, panicking("/boom", "boom")})

	w := do(e, request(t, http.MethodGet, "/boom", ""))

	requireProblem(t, w, http.StatusInternalServerError)
	assert.Empty(t, w.Header().Values("X-Handler"))

	_, found := rec.panicked()
	assert.True(t, found)
}

func TestHandlerDuplicateRouteFailsTheBuild(t *testing.T) {
	t.Parallel()

	_, err := httprouter.NewProvider(httprouter.ProviderParams{})(plain(), []httprouter.Handler{usersA{}, usersB{}})
	require.ErrorIs(t, err, httprouter.ErrRouteRegistration)
	assert.Regexp(t, `httprouter_test\.users[AB]`, err.Error())
}

func TestHandlerPanickingRegisterFailsTheBuild(t *testing.T) {
	t.Parallel()

	_, err := httprouter.NewProvider(httprouter.ProviderParams{})(plain(), []httprouter.Handler{broken{}})
	require.ErrorIs(t, err, httprouter.ErrRouteRegistration)
	assert.Contains(t, err.Error(), "httprouter_test.broken")
	assert.Contains(t, err.Error(), "assignment to entry in nil map")

	_, isRuntimeError := errors.AsType[runtime.Error](err)
	assert.True(t, isRuntimeError)
}

func TestHandlerNilIsLeftOut(t *testing.T) {
	t.Parallel()

	var nilPointer *pointerHandler

	e := router(t, plain(), nil, nilPointer, get("/x", "x"))

	assert.Equal(t, "x", do(e, request(t, http.MethodGet, "/x", "")).Body.String())
	requireProblem(t, do(e, request(t, http.MethodGet, "/pointer", "")), http.StatusNotFound)
}

func TestHandlerNoneAnswersNotFound(t *testing.T) {
	t.Parallel()

	requireProblem(t, do(router(t, plain()), request(t, http.MethodGet, "/", "")), http.StatusNotFound)
}
