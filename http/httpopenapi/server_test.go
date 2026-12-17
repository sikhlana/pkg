package httpopenapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httpopenapi"
	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver"
)

// servers is what a test injects to reach the named servers, as an app would.
type servers struct {
	fx.In

	API   *httpserver.Server `name:"httpserver:server:api"   optional:"true"`
	Admin *httpserver.Server `name:"httpserver:server:admin" optional:"true"`
}

// sites is a handler constructor recording GET /sites/:id through its server's document.
func sites(d *httpopenapi.Document) httprouter.Handler {
	return recording(func(g *httpopenapi.Group) {
		g.GET("/sites/:id", ok, httpopenapi.Responds[site](http.StatusOK))
	})(d)
}

// users is a handler constructor recording GET /users through its server's document.
func users(d *httpopenapi.Document) httprouter.Handler {
	return recording(func(g *httpopenapi.Group) {
		g.GET("/users", ok)
	})(d)
}

// site is a response type.
type site struct {
	ID   string `json:"id"`
	Host string `json:"host"`
}

// config returns a router Spec for a plaintext server on 127.0.0.1:0, at the default settings.
func config() httprouter.Spec {
	return httprouter.Spec{
		Config: httprouter.Config{Config: httpserver.Config{Host: "127.0.0.1", ShutdownTimeout: time.Second}},
	}
}

// start runs an app of opts beside the modules a documented server needs, until the test ends, and returns its
// servers.
func start(t *testing.T, opts ...fx.Option) servers {
	t.Helper()

	var s servers

	all := append([]fx.Option{
		httpserver.Module, httprouter.Module, httpnegotiation.Module,
		fx.Supply(slog.New(slog.DiscardHandler)), fx.Populate(&s),
	}, opts...)

	app := fxtest.New(t, all...)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	return s
}

// listen serves srv on its listener until the test ends, and returns its base URL.
func listen(t *testing.T, srv *httpserver.Server) string {
	t.Helper()

	require.NoError(t, srv.Listen(t.Context()))

	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	done := make(chan error, 1)

	go func() { done <- srv.Serve(ctx) }()

	t.Cleanup(func() {
		cancel()
		require.NoError(t, <-done)
	})

	return "http://" + srv.Addr().String()
}

// fetch sends a GET for url with header and returns the response's status and body.
func fetch(t *testing.T, url string, header http.Header) (int, []byte) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	require.NoError(t, err)

	maps.Copy(req.Header, header)

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)

	defer resp.Body.Close()

	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return resp.StatusCode, b
}

// served fetches the document at the default path from the server at base, requiring a valid one.
func served(t *testing.T, base string) *openapi3.T {
	t.Helper()

	status, body := fetch(t, base+httpopenapi.DefaultPath, nil)
	require.Equal(t, http.StatusOK, status, string(body))

	doc, err := openapi3.NewLoader().LoadFromData(body)
	require.NoError(t, err)
	require.NoError(t, doc.Validate(t.Context()))

	return doc
}

// paths returns doc's paths, sorted.
func paths(doc *openapi3.T) []string {
	return slices.Sorted(maps.Keys(doc.Paths.Map()))
}

func TestProvideServerServesDocument(t *testing.T) {
	t.Parallel()

	s := start(t, httpopenapi.ProvideServer("api", config, nil, sites))
	doc := served(t, listen(t, s.API))

	assert.Equal(t, "3.1.0", doc.OpenAPI)
	assert.Equal(t, []string{"/sites/{id}"}, paths(doc))
}

func TestProvideServerTwoServersTwoDocuments(t *testing.T) {
	t.Parallel()

	s := start(t,
		httpopenapi.ProvideServer("api", config, nil, sites),
		httpopenapi.ProvideServer("admin", config, nil, users),
	)

	assert.Equal(t, []string{"/sites/{id}"}, paths(served(t, listen(t, s.API))))
	assert.Equal(t, []string{"/users"}, paths(served(t, listen(t, s.Admin))))
}

func TestProvideServerHandlerOnTwoServersRecordsIntoEach(t *testing.T) {
	t.Parallel()

	s := start(t,
		httpopenapi.ProvideServer("api", config, nil, sites),
		httpopenapi.ProvideServer("admin", config, nil, sites, users),
	)

	assert.Equal(t, []string{"/sites/{id}"}, paths(served(t, listen(t, s.API))))
	assert.Equal(t, []string{"/sites/{id}", "/users"}, paths(served(t, listen(t, s.Admin))))
}

func TestProvideServerHandlerOnPlainServerFailsStartup(t *testing.T) {
	t.Parallel()

	app := fx.New(fx.NopLogger,
		httpserver.Module, httprouter.Module, httpnegotiation.Module,
		httprouter.ProvideServer("api", config, sites),
		fx.Invoke(fx.Annotate(func(*httpserver.Server) {}, fx.ParamTags(httpserver.NameTag("api")))),
	)

	require.Error(t, app.Err())
	assert.ErrorContains(t, app.Err(), "*httpopenapi.Document")
}

func TestProvideServerDefaults(t *testing.T) {
	t.Parallel()

	s := start(
		t,
		httpopenapi.ProvideServer("api", config, func() httpopenapi.Spec { return httpopenapi.Spec{} }, sites),
	)
	doc := served(t, listen(t, s.API))

	assert.Equal(t, "api", doc.Info.Title)
	assert.Equal(t, httpopenapi.DefaultVersion, doc.Info.Version)
	assert.Equal(t, "0.0.0", httpopenapi.DefaultVersion)
	assert.Equal(t, "/openapi.json", httpopenapi.DefaultPath)
}

func TestProvideServerSpecSettings(t *testing.T) {
	t.Parallel()

	spec := func() httpopenapi.Spec {
		return httpopenapi.Spec{
			Config: httpopenapi.Config{ServerURLs: []string{"https://api.example.com"}},
			Title:  "Sites", Version: "1.2.0", Description: "Manages sites.",
		}
	}

	s := start(t, httpopenapi.ProvideServer("api", config, spec, sites))
	doc := served(t, listen(t, s.API))

	assert.Equal(t, "Sites", doc.Info.Title)
	assert.Equal(t, "1.2.0", doc.Info.Version)
	assert.Equal(t, "Manages sites.", doc.Info.Description)
	require.Len(t, doc.Servers, 1)
	assert.Equal(t, "https://api.example.com", doc.Servers[0].URL)
}

func TestProvideServerMovedAndGated(t *testing.T) {
	t.Parallel()

	gate := func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if c.Request().Header.Get("Authorization") == "" {
				return echo.ErrUnauthorized
			}

			return next(c)
		}
	}

	spec := func() httpopenapi.Spec {
		return httpopenapi.Spec{
			Path: "/_meta/openapi.json", Middleware: []echo.MiddlewareFunc{gate},
		}
	}

	s := start(t, httpopenapi.ProvideServer("api", config, spec, sites))
	base := listen(t, s.API)

	status, _ := fetch(t, base+"/_meta/openapi.json", nil)
	assert.Equal(t, http.StatusUnauthorized, status)

	status, _ = fetch(t, base+"/openapi.json", http.Header{"Authorization": {"Bearer t"}})
	assert.Equal(t, http.StatusNotFound, status)

	status, _ = fetch(t, base+"/sites/a", nil)
	assert.Equal(t, http.StatusOK, status)

	status, body := fetch(t, base+"/_meta/openapi.json", http.Header{"Authorization": {"Bearer t"}})
	require.Equal(t, http.StatusOK, status)

	doc, err := openapi3.NewLoader().LoadFromData(body)
	require.NoError(t, err)
	assert.Equal(t, []string{"/sites/{id}"}, paths(doc))
}

func TestProvideServerServesHTTPRoutersRoutes(t *testing.T) {
	t.Parallel()

	routesProbe := func() httprouter.Handler {
		return httprouter.RegisterFunc(func(g *echo.Group) {
			g.GET("/routes", func(c *echo.Context) error {
				var keys []string

				for _, r := range c.Echo().Router().Routes() {
					keys = append(keys, r.Method+" "+r.Path)
				}

				slices.Sort(keys)

				return c.JSON(http.StatusOK, keys)
			})
		})
	}

	ping := func() httprouter.Handler {
		return httprouter.RegisterFunc(func(g *echo.Group) {
			g.GET("/ping", ok)
			g.POST("/sites", ok)
		})
	}

	s := start(t,
		httprouter.ProvideServer("api", config, routesProbe, ping),
		httpopenapi.ProvideServer("admin", config, nil, routesProbe, ping),
	)

	routes := func(base string) []string {
		status, body := fetch(t, base+"/routes", nil)
		require.Equal(t, http.StatusOK, status)

		var keys []string

		require.NoError(t, json.Unmarshal(body, &keys))

		return keys
	}

	plainRoutes := routes(listen(t, s.API))
	documented := slices.DeleteFunc(routes(listen(t, s.Admin)), func(k string) bool {
		return k == "GET /openapi.json" || k == "HEAD /openapi.json"
	})

	assert.Equal(t, []string{"GET /ping", "GET /routes", "POST /sites"}, plainRoutes)
	assert.Equal(t, plainRoutes, documented)
}

func TestProvideServerFailsForAnInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"a b", "API", "api.v1"} {
		app := fx.New(fx.NopLogger, httpserver.Module, httprouter.Module, httpopenapi.ProvideServer(name, config, nil))

		require.ErrorIs(t, app.Err(), httpopenapi.ErrInvalidName, name)
		assert.ErrorContains(t, app.Err(), name)
	}
}

func TestProvideServerFailsForASpecReturningTheConfig(t *testing.T) {
	t.Parallel()

	routerConfig := func() httprouter.Config { return config().Config }

	app := fx.New(fx.NopLogger,
		httpserver.Module, httprouter.Module, httpnegotiation.Module,
		httpopenapi.ProvideServer("api", routerConfig, nil, sites),
	)

	require.ErrorIs(t, app.Err(), httpopenapi.ErrInvalidBuild)
	assert.ErrorContains(t, app.Err(), `"api"`)
}

func TestProvideServerAppliesTheRoutersSettings(t *testing.T) {
	t.Parallel()

	limited := func() httprouter.Spec {
		spec := config()
		spec.BodyLimit = 1 << 10 // 1 KiB

		return spec
	}

	echoes := func(d *httpopenapi.Document) httprouter.Handler {
		return recording(func(g *httpopenapi.Group) {
			g.POST("/echo", func(c *echo.Context) error {
				_, err := io.Copy(io.Discard, c.Request().Body)
				if err != nil {
					return err
				}

				return c.NoContent(http.StatusNoContent)
			}, httpopenapi.RespondsEmpty(http.StatusNoContent))
		})(d)
	}

	h := start(t, httpopenapi.ProvideServer("api", limited, nil, echoes)).API.Handler()

	post := func(size int) int {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/echo",
			strings.NewReader(strings.Repeat("a", size)))
		w := httptest.NewRecorder()

		h.ServeHTTP(w, req)

		return w.Code
	}

	assert.Equal(t, http.StatusNoContent, post(512), "a body under the limit passes")
	assert.Equal(t, http.StatusRequestEntityTooLarge, post(2<<10))
	assert.Equal(t, []string{"/echo"}, paths(load(t, h, httpopenapi.DefaultPath)), "served on the limited router")
}
