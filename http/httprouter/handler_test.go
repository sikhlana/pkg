package httprouter_test

import (
	"context"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/sikhlana/pkg/http/httprouter"
	"github.com/sikhlana/pkg/http/httpserver"
	"github.com/sikhlana/pkg/kernelrun"
)

// probes is a net/http handler serving only GET /healthz, answering every other path with "other " and the path it
// saw, and counting its calls.
type probes struct {
	calls atomic.Int32
}

func (p *probes) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.calls.Add(1)

	if r.Method == http.MethodGet && r.URL.Path == "/healthz" {
		_, _ = io.WriteString(w, "healthy")

		return
	}

	_, _ = io.WriteString(w, "other "+r.Method+" "+r.URL.Path)
}

func TestMountServesRequestsUnderThePrefix(t *testing.T) {
	t.Parallel()

	p := &probes{}
	e := router(t, plain(), httprouter.Mount("/health", p))

	w := do(e, request(t, http.MethodGet, "/health/healthz", ""))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "healthy", w.Body.String(), "the mounted handler saw /healthz")

	w = do(e, request(t, http.MethodPost, "/health/reset", ""))
	assert.Equal(t, "other POST /reset", w.Body.String(), "every method reaches it")
}

func TestMountAnswersUnknownPathsUnderThePrefix(t *testing.T) {
	t.Parallel()

	p := &probes{}

	w := do(router(t, plain(), httprouter.Mount("/health", p)), request(t, http.MethodGet, "/health/other", ""))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "other GET /other", w.Body.String())
}

func TestMountLeavesOtherPathsToTheRouter(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"/unknown", "/health", "/health/", "/healthz"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			p := &probes{}
			e := router(t, plain(), httprouter.Mount("/health", p), get("/ping", "pong"))

			requireProblem(t, do(e, request(t, http.MethodGet, path, "")), http.StatusNotFound)
			assert.Zero(t, p.calls.Load(), "the mounted handler wasn't called")
		})
	}
}

func TestMountNamesTheSpanForThePrefix(t *testing.T) {
	t.Parallel()

	span := traced(t, router(t, plain(), httprouter.Mount("/health", &probes{})),
		request(t, http.MethodGet, "/health/healthz", ""))

	assert.Equal(t, "/health/*", routeOf(span))
}

func TestMountInvalidPrefixFailsTheBuild(t *testing.T) {
	t.Parallel()

	for _, prefix := range []string{"", "health", "/health/", "/"} {
		t.Run(prefix, func(t *testing.T) {
			t.Parallel()

			_, err := httprouter.NewProvider(httprouter.ProviderParams{})(plain(),
				[]httprouter.Handler{httprouter.Mount(prefix, &probes{})})

			require.ErrorIs(t, err, httprouter.ErrInvalidPrefix)
			require.ErrorIs(t, err, httprouter.ErrRouteRegistration)
			assert.Contains(t, err.Error(), `"`+prefix+`"`)
		})
	}
}

func TestMountTwiceOnOnePrefixFailsTheBuild(t *testing.T) {
	t.Parallel()

	_, err := httprouter.NewProvider(httprouter.ProviderParams{})(plain(), []httprouter.Handler{
		httprouter.Mount("/health", &probes{}),
		httprouter.Mount("/health", &probes{}),
	})

	require.ErrorIs(t, err, httprouter.ErrRouteRegistration)
	assert.NotErrorIs(t, err, httprouter.ErrInvalidPrefix)
}

func TestMountOnSeveralServers(t *testing.T) {
	t.Parallel()

	p := &probes{}

	var answers []string

	probe := kernelrun.ProvideRunner("probe", func(s servers) kernelrun.Func {
		return func(ctx context.Context) error {
			for _, srv := range []*httpserver.Server{s.API, s.Admin} {
				resp, err := fetch(ctx, srv, http.MethodGet, "/health/healthz", "", nil)
				if err != nil {
					return err
				}

				answers = append(answers, resp.Body)
			}

			return nil
		}
	})

	mountProbes := func(h *probes) httprouter.Handler { return httprouter.Mount("/health", h) }

	require.NoError(t, kernelrun.Run(t.Context(), kernelrun.Options{StopTimeout: 5 * time.Second},
		modules(),
		fx.Supply(p),
		httprouter.ProvideServer("api", plain, mountProbes),
		httprouter.ProvideServer("admin", plain, mountProbes),
		httpserver.ProvideRunner("api"),
		httpserver.ProvideRunner("admin"),
		probe,
	))

	assert.Equal(t, []string{"healthy", "healthy"}, answers)
	assert.Equal(t, int32(2), p.calls.Load(), "one handler served both")
}

func TestRegisterFuncRegistersRoutes(t *testing.T) {
	t.Parallel()

	e := router(t, plain(), httprouter.RegisterFunc(func(g *echo.Group) {
		g.GET("/healthz", text("healthy"))
	}))

	w := do(e, request(t, http.MethodGet, "/healthz", ""))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "healthy", w.Body.String())
}

func TestRegisterFuncMiddlewareStaysOnItsRoutes(t *testing.T) {
	t.Parallel()

	e := router(t, plain(),
		httprouter.RegisterFunc(func(g *echo.Group) {
			g.Use(mark("probes"))
			g.GET("/healthz", text("healthy"))
		}),
		get("/ping", "pong"),
	)

	assert.Equal(t, "probes", do(e, request(t, http.MethodGet, "/healthz", "")).Header().Get("X-Handler"))
	assert.Empty(t, do(e, request(t, http.MethodGet, "/ping", "")).Header().Get("X-Handler"))
}

func TestRegisterFuncThroughProvideServer(t *testing.T) {
	t.Parallel()

	resp := call(t, http.MethodGet, "/healthz", "", nil,
		httprouter.ProvideServer("api", plain, func() httprouter.Handler {
			return httprouter.RegisterFunc(func(g *echo.Group) {
				g.GET("/healthz", echo.WrapHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					_, _ = io.WriteString(w, "OK")
				})))
			})
		}),
	)

	assert.Equal(t, http.StatusOK, resp.Status)
	assert.Equal(t, "OK", resp.Body)
}
