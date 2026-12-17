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

	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpserver/clientip"
	"go.saifmahmud.name/pkg/kernelrun"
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

	trusting := func() httprouter.Spec {
		spec := plain()
		spec.Config.TrustedProxies = clientip.TrustedProxies{Loopback: true}

		return spec
	}

	resp := call(t, http.MethodGet, "/ip", "", http.Header{echo.HeaderXForwardedFor: {"203.0.113.7"}},
		httprouter.ProvideServer("api", trusting, realIP),
	)

	assert.Equal(t, http.StatusOK, resp.Status)
	assert.Equal(t, "203.0.113.7", resp.Body)
}

func TestProvideServerBuildsNothingWhenUnused(t *testing.T) {
	t.Parallel()

	var specCalls, handlerCalls atomic.Int32

	app := fxtest.New(t,
		modules(),
		httprouter.ProvideServer("api",
			func() httprouter.Spec {
				specCalls.Add(1)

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

	assert.Zero(t, specCalls.Load())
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
			return httpserver.Spec{Config: plain().Config.Config, Handler: http.NotFoundHandler()}
		}),
	)

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), "httpserver:instance::wired:api")
}

func TestProvideServerRejectsAnInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"api:v1", "API", "api.v1", ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := fx.New(fx.NopLogger, modules(), httprouter.ProvideServer(name, plain))

			require.ErrorIs(t, app.Err(), httprouter.ErrInvalidName)
			assert.Contains(t, app.Err().Error(), fmt.Sprintf("%q", name))
		})
	}
}

func TestProvideServerRejectsAConstructorReturningTheConfig(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(fx.NopLogger,
		modules(),
		httprouter.ProvideServer("api", func() httprouter.Config {
			calls.Add(1)

			return plain().Config
		}),
	)

	require.ErrorIs(t, app.Err(), httprouter.ErrInvalidBuild)
	assert.Contains(t, app.Err().Error(), `"api"`)
	assert.Zero(t, calls.Load())
}

func TestProvideServerFailsOnABadSetting(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		modify func(s *httprouter.Spec)
		want   string
		is     error
	}{
		{
			name:   "negative context timeout",
			modify: func(s *httprouter.Spec) { s.ContextTimeout = -time.Second },
			want:   "Settings.ContextTimeout",
		},
		{
			name: "wildcard with credentials",
			modify: func(s *httprouter.Spec) {
				s.Config.CORS = httprouter.CORSConfig{Enabled: true, AllowOrigins: []string{"*"}}
				s.CORS.AllowCredentials = true
			},
			want: "Settings.CORS.AllowCredentials",
			is:   httprouter.ErrCORSWildcardCredentials,
		},
		{
			name:   "samesite none without secure",
			modify: func(s *httprouter.Spec) { s.CSRF = httprouter.CSRFSettings{Enabled: true, CookieSameSite: "none"} },
			want:   "Settings.CSRF.CookieSameSite",
			is:     httprouter.ErrCSRFSameSiteNoneRequiresSecure,
		},
		{
			name:   "cookie token lookup",
			modify: func(s *httprouter.Spec) { s.CSRF = httprouter.CSRFSettings{Enabled: true, TokenLookup: "cookie:_csrf"} },
			want:   "Settings.CSRF.TokenLookup",
			is:     httprouter.ErrCSRFInvalidTokenLookup,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			app := fx.New(fx.NopLogger,
				modules(),
				httprouter.ProvideServer("api", func() httprouter.Spec {
					s := plain()
					tt.modify(&s)

					return s
				}),
				fx.Invoke(func(servers) {}),
			)

			require.Error(t, app.Err())

			if tt.is != nil {
				require.ErrorIs(t, app.Err(), tt.is)
			}

			assert.Contains(t, app.Err().Error(), `building router "api"`)
			assert.Contains(t, app.Err().Error(), tt.want)
		})
	}
}

func TestProvideServerServesWithTheServersSettings(t *testing.T) {
	t.Parallel()

	slow := route{method: http.MethodGet, path: "/slow", h: func(c *echo.Context) error {
		time.Sleep(600 * time.Millisecond)

		return c.String(http.StatusOK, "late")
	}}

	var got servers

	app := fxtest.New(t,
		modules(),
		httprouter.ProvideServer("api", func() httprouter.Spec {
			s := plain()
			s.WriteTimeout = 200 * time.Millisecond

			return s
		}, func() route { return get("/ping", "pong") }, func() route { return slow }),
		fx.Invoke(func(s servers) { got = s }),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	require.NoError(t, got.API.Listen(t.Context()))

	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)

	go func() { served <- got.API.Serve(ctx) }()

	ping, err := fetch(t.Context(), got.API, http.MethodGet, "/ping", "", nil)
	require.NoError(t, err)
	assert.Equal(t, "pong", ping.Body)

	_, err = fetch(t.Context(), got.API, http.MethodGet, "/slow", "", nil)
	require.Error(t, err, "the write timeout cut the response")

	cancel()
	require.NoError(t, <-served)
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

	spec := func() httprouter.Spec {
		s := plain()
		s.BodyLimit = 4
		s.Config.CORS = httprouter.CORSConfig{Enabled: true, AllowOrigins: []string{"https://app.example.com"}}
		s.CSRF = httprouter.CSRFSettings{Enabled: true}

		return s
	}

	server := httprouter.ProvideServer("api", spec, func() route { return get("/ping", "pong") }, func() route {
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
		return func(spec httprouter.Spec, handlers []httprouter.Handler, opts ...httprouter.Option) (*echo.Echo, error) {
			e, err := p(spec, handlers, opts...)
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
