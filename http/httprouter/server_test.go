package httprouter_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/sikhlana/pkg/http/httprouter"
	"github.com/sikhlana/pkg/http/httpserver"
	"github.com/sikhlana/pkg/http/httpserver/clientip"
	"github.com/sikhlana/pkg/kernelrun"
)

// servers is what a test injects to reach the named servers, as an app would.
type servers struct {
	fx.In

	API   *httpserver.Server `name:"httpserver:server:api"   optional:"true"`
	Admin *httpserver.Server `name:"httpserver:server:admin" optional:"true"`
}

// response is what call read back from a server.
type response struct {
	Status int
	Header http.Header
	Body   string
}

// notAHandler is a type that doesn't implement Handler.
type notAHandler struct{}

func TestProvideServerServesThroughHTTPServer(t *testing.T) {
	t.Parallel()

	resp := call(t, http.MethodGet, "/ping", "", nil,
		httprouter.ProvideServer("api", plain, func() route { return get("/ping", "pong") }),
	)

	assert.Equal(t, http.StatusOK, resp.Status)
	assert.Equal(t, "pong", resp.Body)
}

func TestProvideServerRealIPFollowsTrustedProxies(t *testing.T) {
	t.Parallel()

	trusting := func() httprouter.Config {
		cfg := plain()
		cfg.TrustedProxies = clientip.TrustedProxies{Loopback: true}

		return cfg
	}

	resp := call(t, http.MethodGet, "/ip", "", http.Header{echo.HeaderXForwardedFor: {"203.0.113.7"}},
		httprouter.ProvideServer("api", trusting, realIP),
	)

	assert.Equal(t, http.StatusOK, resp.Status)
	assert.Equal(t, "203.0.113.7", resp.Body)
}

func TestProvideServerBuildsNothingWhenUnused(t *testing.T) {
	t.Parallel()

	var configCalls, handlerCalls atomic.Int32

	app := fxtest.New(t,
		modules(),
		httprouter.ProvideServer("api",
			func() httprouter.Config {
				configCalls.Add(1)

				return plain()
			},
			func() route {
				handlerCalls.Add(1)

				return get("/ping", "pong")
			},
		),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Zero(t, configCalls.Load())
	assert.Zero(t, handlerCalls.Load())
}

func TestProvideServerAppliesHTTPServerMiddleware(t *testing.T) {
	t.Parallel()

	resp := call(t, http.MethodGet, "/nowhere", "", nil,
		httprouter.ProvideServer("api", plain, func() route { return get("/ping", "pong") }),
		httpserver.ProvideMiddleware("api", func() httpserver.Middleware {
			return httpserver.MiddlewareFunc(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
				w.Header().Set("X-Outer", "yes")
				next.ServeHTTP(w, r)
			})
		}),
	)

	assert.Equal(t, http.StatusNotFound, resp.Status)
	assert.Equal(t, "yes", resp.Header.Get("X-Outer"))
}

func TestProvideServerFailsForANameDeclaredTwice(t *testing.T) {
	t.Parallel()

	app := fx.New(fx.NopLogger,
		modules(),
		httprouter.ProvideServer("api", plain),
		httpserver.ProvideServer("api", func() httpserver.Spec {
			return httpserver.Spec{Config: plain().Config, Handler: http.NotFoundHandler()}
		}),
	)

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), "httpserver:server:api")
}

func TestProvideServerRejectsAnInvalidName(t *testing.T) {
	t.Parallel()

	app := fx.New(fx.NopLogger, modules(), httprouter.ProvideServer("api:v1", plain))

	require.ErrorIs(t, app.Err(), httprouter.ErrInvalidName)
	assert.Contains(t, app.Err().Error(), `"api:v1"`)
}

func TestProvideServerBuildsAHandlerForEachServer(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	newPing := func() route {
		calls.Add(1)

		return get("/ping", "pong")
	}

	var got servers

	app := fxtest.New(t,
		modules(),
		httprouter.ProvideServer("api", plain, newPing),
		httprouter.ProvideServer("admin", plain, newPing),
		fx.Invoke(func(s servers) { got = s }),
	)
	app.RequireStart()

	assert.NotNil(t, got.API)
	assert.NotNil(t, got.Admin)
	assert.Equal(t, int32(2), calls.Load())

	app.RequireStop()
}

func TestProvideServerRejectsAConstructorThatIsntAHandler(t *testing.T) {
	t.Parallel()

	app := fx.New(fx.NopLogger,
		modules(),
		httprouter.ProvideServer("api", plain, func() notAHandler { return notAHandler{} }),
	)

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), "notAHandler")
}

func TestProvideServerFailsOnADuplicateRoute(t *testing.T) {
	t.Parallel()

	app := fx.New(fx.NopLogger,
		modules(),
		httprouter.ProvideServer("api", plain, func() usersA { return usersA{} }, func() usersB { return usersB{} }),
		fx.Invoke(func(servers) {}),
	)

	require.ErrorIs(t, app.Err(), httprouter.ErrRouteRegistration)
	assert.Contains(t, app.Err().Error(), `building router "api"`)
}

func TestDecoratedProviderRunsInsideTheStandardStack(t *testing.T) {
	t.Parallel()

	var (
		calls atomic.Int32
		seen  atomic.Value
	)

	observe := func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			calls.Add(1)

			_, hasDeadline := c.Request().Context().Deadline()
			res := c.Response().Header()

			seen.Store(fmt.Sprintf("deadline=%t cors=%s csrf=%t",
				hasDeadline,
				res.Get(echo.HeaderAccessControlAllowOrigin),
				strings.Contains(res.Get("Set-Cookie"), "_csrf="),
			))

			return next(c)
		}
	}

	cfg := func() httprouter.Config {
		c := plain()
		c.BodyLimit = 4
		c.CORS = httprouter.CORSConfig{Enabled: true, AllowOrigins: []string{"https://app.example.com"}}
		c.CSRF = httprouter.CSRFConfig{Enabled: true}

		return c
	}

	server := httprouter.ProvideServer("api", cfg, func() route { return get("/ping", "pong") }, func() route {
		return route{method: http.MethodPost, path: "/echo", h: text("echo")}
	})

	resp := call(t, http.MethodGet, "/ping", "", nil, server, decorate(observe))

	assert.Equal(t, http.StatusOK, resp.Status)
	assert.Equal(t, "deadline=true cors=https://app.example.com csrf=true", seen.Load())

	// Sec-Fetch-Site gets the request past CSRF, which runs before the body limit.
	sameOrigin := http.Header{echo.HeaderSecFetchSite: {"same-origin"}}
	tooLarge := call(t, http.MethodPost, "/echo", "12345", sameOrigin, server, decorate(observe))

	assert.Equal(t, http.StatusRequestEntityTooLarge, tooLarge.Status)
	assert.Equal(t, int32(1), calls.Load(), "runs after the body limit")
}

func TestDecoratedProviderPanicIsRecovered(t *testing.T) {
	t.Parallel()

	rec := newRecorder()

	boom := func(echo.HandlerFunc) echo.HandlerFunc {
		return func(*echo.Context) error { panic("decorated boom") }
	}

	resp := call(t, http.MethodGet, "/ping", "", nil,
		fx.Replace(slog.New(rec)),
		httprouter.ProvideServer("api", plain, func() route { return get("/ping", "pong") }),
		decorate(boom),
	)

	assert.Equal(t, http.StatusInternalServerError, resp.Status)
	assert.Equal(t, echo.MIMEApplicationProblemJSON, resp.Header.Get(echo.HeaderContentType))

	got, found := rec.panicked()
	require.True(t, found)
	assert.Equal(t, "decorated boom", got.Attrs["error"])
	assert.Equal(t, "api", got.Attrs["server"])
}

// modules returns httpserver's and httprouter's Modules and a logger that discards, as every test app lists them.
func modules() fx.Option {
	return fx.Options(httpserver.Module, httprouter.Module, fx.Supply(slog.New(slog.DiscardHandler)))
}

// decorate returns a decoration of the Provider that adds m to every router it builds.
func decorate(m echo.MiddlewareFunc) fx.Option {
	return fx.Decorate(func(p httprouter.Provider) httprouter.Provider {
		return func(cfg httprouter.Config, handlers []httprouter.Handler, opts ...httprouter.Option) (*echo.Echo, error) {
			e, err := p(cfg, handlers, opts...)
			if err != nil {
				return nil, err
			}

			e.Use(m)

			return e, nil
		}
	})
}

// call runs an app of opts under kernelrun, serving the server api, sends it a request for method and target with
// body and header once it has started, and returns the response. The app stops once the response is read.
func call(t *testing.T, method, target, body string, header http.Header, opts ...fx.Option) response {
	t.Helper()

	var resp response

	probe := kernelrun.ProvideRunner("probe", func(s servers) kernelrun.Func {
		return func(ctx context.Context) error {
			var err error

			resp, err = fetch(ctx, s.API, method, target, body, header)

			return err
		}
	})

	all := append([]fx.Option{modules(), httpserver.ProvideRunner("api"), probe}, opts...)

	require.NoError(t, kernelrun.Run(t.Context(), kernelrun.Options{StopTimeout: 5 * time.Second}, all...))

	return resp
}

// fetch sends a request for method and target with body and header, from the origin https://app.example.com, to s,
// which is listening, and reads back the response. It asserts nothing, since it runs on a kernelrun runner's
// goroutine.
func fetch(
	ctx context.Context,
	s *httpserver.Server,
	method, target, body string,
	header http.Header,
) (response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://"+s.Addr().String()+target, strings.NewReader(body))
	if err != nil {
		return response{}, err
	}

	maps.Copy(req.Header, header)

	req.Header.Set(echo.HeaderOrigin, "https://app.example.com")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return response{}, err
	}

	defer resp.Body.Close()

	b, err := io.ReadAll(resp.Body)

	return response{Status: resp.StatusCode, Header: resp.Header, Body: string(b)}, err
}
