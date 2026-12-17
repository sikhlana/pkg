package httpopenapi_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpopenapi"
	"go.saifmahmud.name/pkg/http/httpproblem"
	"go.saifmahmud.name/pkg/http/httprouter"
)

// recorder is a slog.Handler that keeps every record's message and error attribute.
type recorder struct {
	mu       sync.Mutex
	messages []string
	errors   []string
}

func (*recorder) Enabled(context.Context, slog.Level) bool { return true }

func (r *recorder) Handle(_ context.Context, rec slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.messages = append(r.messages, rec.Message)

	rec.Attrs(func(a slog.Attr) bool {
		if a.Key == "error" {
			r.errors = append(r.errors, a.Value.String())
		}

		return true
	})

	return nil
}

func (r *recorder) WithAttrs([]slog.Attr) slog.Handler { return r }

func (r *recorder) WithGroup(string) slog.Handler { return r }

func TestHandlerListsPlainRoutesBare(t *testing.T) {
	t.Parallel()

	doc := document(t, plain(func(g *echo.Group) {
		g.GET("/ping", ok)
		g.DELETE("/sites/:id", ok)
	}))

	ping := operation(t, doc, http.MethodGet, "/ping")

	assert.Nil(t, ping.RequestBody)
	assert.Empty(t, ping.Parameters)
	assert.Equal(t, 1, ping.Responses.Len())
	assert.Equal(t, "#/components/schemas/Problem", problemRef(t, ping.Responses.Default()))

	parameter(t, operation(t, doc, http.MethodDelete, "/sites/{id}"), "path", "id")
}

func TestHandlerLeavesOutWhatOpenAPICantRepresent(t *testing.T) {
	t.Parallel()

	doc := document(t,
		func(*httpopenapi.Document) httprouter.Handler {
			return httprouter.Mount("/health", http.NotFoundHandler())
		},
		plain(func(g *echo.Group) {
			g.GET("/ping", ok)
			g.Add("QUERY", "/search", ok)
			g.Add(http.MethodConnect, "/tunnel", ok)
			g.GET("/files/*", ok)
			g.RouteNotFound("/missing/*", ok)
		}),
	)

	assert.Equal(t, []string{"/ping"}, paths(doc))
}

func TestHandlerLeavesOutItsOwnRoutes(t *testing.T) {
	t.Parallel()

	e := router(
		t,
		httpopenapi.Params{Spec: httpopenapi.Spec{Settings: httpopenapi.Settings{Path: "/meta/openapi.json"}}},
		plain(func(g *echo.Group) {
			g.POST("/meta/openapi.json", ok)
		}),
	)

	doc := load(t, e, "/meta/openapi.json")

	assert.Equal(t, []string{"/meta/openapi.json"}, paths(doc))
	assert.Len(t, doc.Paths.Value("/meta/openapi.json").Operations(), 1)
	operation(t, doc, http.MethodPost, "/meta/openapi.json")
}

func TestHandlerConditionalRequest(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{})

	first := get(t, e, httpopenapi.DefaultPath, nil)
	etag := first.Header().Get("ETag")

	require.Equal(t, http.StatusOK, first.Code)
	assert.Equal(t, echo.MIMEApplicationJSON, first.Header().Get(echo.HeaderContentType))
	assert.True(t, strings.HasPrefix(etag, `"`) && strings.HasSuffix(etag, `"`), etag)

	again := get(t, e, httpopenapi.DefaultPath, nil)

	assert.Equal(t, first.Body.String(), again.Body.String())
	assert.Equal(t, etag, again.Header().Get("ETag"))

	cached := get(t, e, httpopenapi.DefaultPath, http.Header{"If-None-Match": {etag}})

	assert.Equal(t, http.StatusNotModified, cached.Code)
	assert.Empty(t, cached.Body.String())
}

func TestHandlerHead(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{})
	body := get(t, e, httpopenapi.DefaultPath, nil)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodHead, httpopenapi.DefaultPath, nil)
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Empty(t, w.Body.String())
	assert.Equal(t, body.Header().Get("ETag"), w.Header().Get("ETag"))
	assert.Equal(t, body.Header().Get("Content-Length"), w.Header().Get("Content-Length"))
}

func TestHandlerFullDocumentValidates(t *testing.T) {
	t.Parallel()

	doc := load(t, router(
		t,
		httpopenapi.Params{
			Spec: httpopenapi.Spec{Config: httpopenapi.Config{ServerURLs: []string{"https://api.example.com"}}},
		},
		recording(func(g *httpopenapi.Group) {
			g.GET("/sites", ok, httpopenapi.Accepts[listSites](), httpopenapi.Responds[[]site](http.StatusOK))
			g.POST("/sites", ok, httpopenapi.Accepts[named](), httpopenapi.Responds[site](http.StatusCreated),
				httpopenapi.Responds[conflict](http.StatusConflict))
			g.PATCH("/sites/:id", ok, httpopenapi.Accepts[patchSite](), httpopenapi.Responds[pointers](http.StatusOK))
			g.DELETE("/sites/:id", ok, httpopenapi.Accepts[siteID](), httpopenapi.RespondsEmpty(http.StatusNoContent))
		}, httpopenapi.Tags("sites")),
		plain(func(g *echo.Group) { g.GET("/ping", ok) }),
		func(*httpopenapi.Document) httprouter.Handler {
			return httprouter.Mount("/health", http.NotFoundHandler())
		},
	), httpopenapi.DefaultPath)

	assert.Equal(t, []string{"/ping", "/sites", "/sites/{id}"}, paths(doc))
}

func TestHandlerFailedAssemblyIsLoggedOnce(t *testing.T) {
	t.Parallel()

	rec := &recorder{}
	e, d, err := standalone(httpopenapi.Params{Logger: slog.New(rec)})
	require.NoError(t, err)

	httpopenapi.FailEncoding(d, errors.New("boom"))

	for range 2 {
		w := get(t, e, httpopenapi.DefaultPath, nil)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.Equal(t, httpproblem.ContentType, w.Header().Get(echo.HeaderContentType))
	}

	assert.Equal(t, []string{"assembling openapi document"}, rec.messages)
}

func TestHandlerConflictingPathsFailAssembly(t *testing.T) {
	t.Parallel()

	rec := &recorder{}
	e, _, err := standalone(httpopenapi.Params{Logger: slog.New(rec)}, plain(func(g *echo.Group) {
		g.GET("/r/:id", ok)
		g.DELETE("/r/:rid", ok)
	}))
	require.NoError(t, err)

	for range 2 {
		assert.Equal(t, http.StatusInternalServerError, get(t, e, httpopenapi.DefaultPath, nil).Code)
	}

	require.Len(t, rec.errors, 1)
	assert.Contains(t, rec.errors[0], httpopenapi.ErrConflictingPaths.Error())
	assert.Contains(t, rec.errors[0], "GET /r/:id")
	assert.Contains(t, rec.errors[0], "DELETE /r/:rid")
}

func TestHandlerSameShapeSameNamesIsOnePath(t *testing.T) {
	t.Parallel()

	doc := document(t, plain(func(g *echo.Group) {
		g.GET("/r/:id", ok)
		g.DELETE("/r/:id", ok)
	}))

	assert.Len(t, doc.Paths.Value("/r/{id}").Operations(), 2)
}

func TestHandlerPathWithTrailingSlash(t *testing.T) {
	t.Parallel()

	e := router(
		t,
		httpopenapi.Params{Spec: httpopenapi.Spec{Settings: httpopenapi.Settings{Path: "/meta/openapi.json/"}}},
	)

	doc := load(t, e, "/meta/openapi.json")

	assert.Empty(t, paths(doc))
	assert.Equal(t, http.StatusOK, get(t, e, "/meta/openapi.json/", nil).Code)
}
