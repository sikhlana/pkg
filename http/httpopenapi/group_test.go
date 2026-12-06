package httpopenapi_test

import (
	"net/http"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpopenapi"
	"go.saifmahmud.name/pkg/http/httprouter"
)

// mark returns middleware that adds value to the response's X-Mark header before calling the rest of the chain.
func mark(value string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			c.Response().Header().Add("X-Mark", value)

			return next(c)
		}
	}
}

func TestGroupRegistersAndRecords(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.Use(mark("group"))
		g.GET("/sites/:id", func(c *echo.Context) error {
			return c.String(http.StatusOK, c.Param("id"))
		}, httpopenapi.Middleware(mark("route")), httpopenapi.Responds[site](http.StatusOK))
	}))

	w := get(t, e, "/sites/a1", nil)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "a1", w.Body.String())
	assert.Equal(t, []string{"group", "route"}, w.Header().Values("X-Mark"))

	doc := load(t, e, httpopenapi.DefaultPath)
	op := operation(t, doc, http.MethodGet, "/sites/{id}")

	assert.Equal(t, "#/components/schemas/httpopenapi_test.site",
		op.Responses.Status(http.StatusOK).Value.Content["application/json"].Schema.Ref)
	assert.Empty(t, get(t, e, httpopenapi.DefaultPath, nil).Header().Values("X-Mark"))
}

func TestGroupRecordsEveryOpenAPIMethod(t *testing.T) {
	t.Parallel()

	doc := document(t, recording(func(g *httpopenapi.Group) {
		g.GET("/r", ok)
		g.PUT("/r", ok)
		g.POST("/r", ok)
		g.DELETE("/r", ok)
		g.OPTIONS("/r", ok)
		g.HEAD("/r", ok)
		g.PATCH("/r", ok)
		g.TRACE("/r", ok)
	}))

	item := doc.Paths.Value("/r")
	require.NotNil(t, item)
	assert.Len(t, item.Operations(), 8)
}

func TestGroupNestedPrefix(t *testing.T) {
	t.Parallel()

	doc := document(t,
		recording(func(g *httpopenapi.Group) {
			g.Group("/v1").GET("/sites", ok)
		}),
		func(d *httpopenapi.Document) httprouter.Handler {
			return httprouter.RegisterFunc(func(g *echo.Group) {
				d.On(g.Group("/v2")).GET("/sites", ok)
			})
		},
	)

	assert.Equal(t, []string{"/v1/sites", "/v2/sites"}, paths(doc))
}

func TestGroupUnrepresentableRouteFailsStartup(t *testing.T) {
	t.Parallel()

	for name, register := range map[string]func(g *httpopenapi.Group){
		"CONNECT /tunnel": func(g *httpopenapi.Group) { g.Add(http.MethodConnect, "/tunnel", ok) },
		"QUERY /search":   func(g *httpopenapi.Group) { g.Add("QUERY", "/search", ok) },
		"GET /files/*":    func(g *httpopenapi.Group) { g.GET("/files/*", ok) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, _, err := standalone(httpopenapi.Params{}, recording(register))

			require.ErrorIs(t, err, httprouter.ErrRouteRegistration)
			require.ErrorIs(t, err, httpopenapi.ErrUnrepresentableRoute)
			require.ErrorContains(t, err, name)
		})
	}
}

func TestGroupDescriptiveOptions(t *testing.T) {
	t.Parallel()

	doc := document(t, recording(func(g *httpopenapi.Group) {
		g.GET("/sites/:id", ok,
			httpopenapi.Summary("Get a site"),
			httpopenapi.Description("Returns the site."),
			httpopenapi.OperationID("getSite"),
			httpopenapi.Tags("admin", "sites"),
			nil,
		)
		g.Group("/nested").GET("/x", ok)
	}, httpopenapi.Tags("sites", "sites"), nil))

	op := operation(t, doc, http.MethodGet, "/sites/{id}")

	assert.Equal(t, "Get a site", op.Summary)
	assert.Equal(t, "Returns the site.", op.Description)
	assert.Equal(t, "getSite", op.OperationID)
	assert.Equal(t, []string{"sites", "admin"}, op.Tags)
	assert.Equal(t, []string{"sites"}, operation(t, doc, http.MethodGet, "/nested/x").Tags)
}

func TestGroupDerivedOperationIDs(t *testing.T) {
	t.Parallel()

	doc := document(t,
		recording(func(g *httpopenapi.Group) {
			g.GET("/sites/:id", ok)
			g.GET("/sites/id", ok)
			g.GET("/", ok, httpopenapi.OperationID("get_sites_id"))
			g.GET("/files/v:version", ok)
			g.POST(`/books/:id\:publish`, ok)
		}),
		plain(func(g *echo.Group) { g.POST("/sites", ok) }),
	)

	ids := map[string]string{}

	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			ids[method+" "+path] = op.OperationID
		}
	}

	assert.Equal(t, map[string]string{
		"GET /":                    "get_sites_id",
		"GET /sites/id":            "get_sites_id_3",
		"GET /sites/{id}":          "get_sites_id_2",
		"POST /sites":              "post_sites",
		"GET /files/v{version}":    "get_files_vversion",
		"POST /books/{id}:publish": "post_books_id_publish",
	}, ids)
}

func TestGroupDuplicateOperationIDFailsStartup(t *testing.T) {
	t.Parallel()

	_, _, err := standalone(httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/sites/:id", ok, httpopenapi.OperationID("getSite"))
		g.GET("/v2/sites/:id", ok, httpopenapi.OperationID("getSite"))
	}))

	require.ErrorIs(t, err, httprouter.ErrRouteRegistration)
	require.ErrorIs(t, err, httpopenapi.ErrDuplicateOperationID)
	require.ErrorContains(t, err, "GET /sites/:id")
	require.ErrorContains(t, err, "GET /v2/sites/:id")
}
