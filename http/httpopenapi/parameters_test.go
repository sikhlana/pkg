package httpopenapi_test

import (
	"net/http"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpopenapi"
)

// offsetQuery is shaped like httppagination's OffsetQuery: an embeddable set of query fields.
type offsetQuery struct {
	Page    *int `query:"page"     validate:"omitempty,gte=1"`
	PerPage *int `query:"per_page" validate:"omitempty,gte=1,lte=100"`
}

// listSites embeds offsetQuery without a binding tag.
type listSites struct {
	offsetQuery
}

// siteID has a typed path parameter.
type siteID struct {
	ID string `param:"id" validate:"uuid" description:"The site's id."`
}

// patchSite has a path parameter and two body fields.
type patchSite struct {
	ID   string `param:"id"`
	Name string `           json:"name"`
	Host string `           json:"host"`
}

// mixed has a header, a query field on a non-GET route, a form field, and a path field with a json tag.
type mixed struct {
	ID      string `json:"id"      param:"id"`
	Token   string `                          header:"X-Token" validate:"required"`
	DryRun  bool   `                                                               query:"dry_run"`
	Upload  string `                                                                               form:"upload"`
	Comment string `json:"comment"`
}

// parameter returns op's parameter name at in, requiring it.
func parameter(t *testing.T, op *openapi3.Operation, in, name string) *openapi3.Parameter {
	t.Helper()

	p := op.Parameters.GetByInAndName(in, name)
	require.NotNil(t, p, "no %s parameter %s", in, name)

	return p
}

func TestParametersPathTemplate(t *testing.T) {
	t.Parallel()

	doc := document(t, recording(func(g *httpopenapi.Group) {
		g.GET("/sites/:siteId/pages/:pageId", ok)
	}))

	op := operation(t, doc, http.MethodGet, "/sites/{siteId}/pages/{pageId}")

	require.Len(t, op.Parameters, 2)

	for i, name := range []string{"siteId", "pageId"} {
		p := op.Parameters[i].Value

		assert.Equal(t, name, p.Name)
		assert.Equal(t, openapi3.ParameterInPath, p.In)
		assert.True(t, p.Required)
		assert.Equal(t, &openapi3.Types{openapi3.TypeString}, p.Schema.Value.Type)
	}
}

func TestParametersQueryFromEmbeddedStruct(t *testing.T) {
	t.Parallel()

	op := operation(t, document(t, recording(func(g *httpopenapi.Group) {
		g.GET("/sites", ok, httpopenapi.Accepts[listSites]())
	})), http.MethodGet, "/sites")

	page := parameter(t, op, openapi3.ParameterInQuery, "page")

	assert.False(t, page.Required)
	assert.Equal(t, &openapi3.Types{openapi3.TypeInteger}, page.Schema.Value.Type)
	assert.InDelta(t, 1.0, *page.Schema.Value.Min, 0)
	assert.InDelta(t, 100.0, *parameter(t, op, openapi3.ParameterInQuery, "per_page").Schema.Value.Max, 0)
	assert.Nil(t, op.RequestBody)
}

func TestParametersTypedPathParameter(t *testing.T) {
	t.Parallel()

	op := operation(t, document(t, recording(func(g *httpopenapi.Group) {
		g.GET("/sites/:id", ok, httpopenapi.Accepts[siteID]())
	})), http.MethodGet, "/sites/{id}")

	require.Len(t, op.Parameters, 1)

	id := parameter(t, op, openapi3.ParameterInPath, "id")

	assert.True(t, id.Required)
	assert.Equal(t, &openapi3.Types{openapi3.TypeString}, id.Schema.Value.Type)
	assert.Equal(t, "uuid", id.Schema.Value.Format)
	assert.Equal(t, "The site's id.", id.Description)
	assert.Nil(t, op.RequestBody)
}

func TestParametersBodyAndParametersTogether(t *testing.T) {
	t.Parallel()

	op := operation(t, document(t, recording(func(g *httpopenapi.Group) {
		g.PATCH("/sites/:id", ok, httpopenapi.Accepts[patchSite]())
	})), http.MethodPatch, "/sites/{id}")

	require.Len(t, op.Parameters, 1)
	parameter(t, op, openapi3.ParameterInPath, "id")

	body := op.RequestBody.Value.Content["application/json"].Schema

	assert.Empty(t, body.Ref)
	assert.ElementsMatch(t, []string{"name", "host"}, keys(body.Value.Properties))
}

func TestParametersWhateverTheMethod(t *testing.T) {
	t.Parallel()

	op := operation(t, document(t, recording(func(g *httpopenapi.Group) {
		g.POST("/sites/:id", ok, httpopenapi.Accepts[mixed]())
	})), http.MethodPost, "/sites/{id}")

	require.Len(t, op.Parameters, 3)

	assert.True(t, parameter(t, op, openapi3.ParameterInHeader, "X-Token").Required)
	assert.False(t, parameter(t, op, openapi3.ParameterInQuery, "dry_run").Required)
	assert.True(t, parameter(t, op, openapi3.ParameterInPath, "id").Required)
	assert.Equal(t, []string{"comment"}, keys(op.RequestBody.Value.Content["application/json"].Schema.Value.Properties))
}

func TestParametersEchoPathForms(t *testing.T) {
	t.Parallel()

	paramValue := func(c *echo.Context) error {
		return c.String(http.StatusOK, c.Param("id")+c.Param("version"))
	}

	e := router(t, httpopenapi.Params{},
		recording(func(g *httpopenapi.Group) {
			g.POST(`/books/:id\:publish`, paramValue)
			g.GET("/files/v:version", paramValue)
			g.POST(`/things\:batchGet`, ok)
		}),
		plain(func(g *echo.Group) {
			g.POST(`/shelves/:id\:archive`, paramValue)
		}),
	)

	doc := load(t, e, httpopenapi.DefaultPath)

	assert.Equal(
		t,
		[]string{"/books/{id}:publish", "/files/v{version}", "/shelves/{id}:archive", "/things:batchGet"},
		paths(doc),
	)
	parameter(t, operation(t, doc, http.MethodPost, "/books/{id}:publish"), openapi3.ParameterInPath, "id")
	parameter(t, operation(t, doc, http.MethodGet, "/files/v{version}"), openapi3.ParameterInPath, "version")
	parameter(t, operation(t, doc, http.MethodPost, "/shelves/{id}:archive"), openapi3.ParameterInPath, "id")
	assert.Empty(t, operation(t, doc, http.MethodPost, "/things:batchGet").Parameters)

	assert.Equal(t, "2", get(t, e, "/files/v2", nil).Body.String())
}

func TestParametersRouteWithoutLeadingSlash(t *testing.T) {
	t.Parallel()

	doc := document(t,
		recording(func(g *httpopenapi.Group) {
			g.GET("", ok, httpopenapi.Summary("Root"))
		}),
		plain(func(g *echo.Group) {
			g.GET("health", ok)
		}),
	)

	assert.Equal(t, []string{"/", "/health"}, paths(doc))
	assert.Equal(t, "Root", operation(t, doc, http.MethodGet, "/").Summary)
}

// limitQuery has query and header fields that also carry json tags.
type limitQuery struct {
	Limit int    `json:"limit" query:"limit" validate:"lte=100"`
	Trace string `json:"trace"                                  header:"X-Trace"`
	Name  string `json:"name"`
}

func TestParametersQueryAndHeaderBesideJSON(t *testing.T) {
	t.Parallel()

	op := operation(t, document(t, recording(func(g *httpopenapi.Group) {
		g.POST("/q", ok, httpopenapi.Accepts[limitQuery]())
	})), http.MethodPost, "/q")

	assert.InDelta(t, 100.0, *parameter(t, op, openapi3.ParameterInQuery, "limit").Schema.Value.Max, 0)
	parameter(t, op, openapi3.ParameterInHeader, "X-Trace")
	assert.Equal(t, []string{"name"}, keys(op.RequestBody.Value.Content["application/json"].Schema.Value.Properties))

	get := operation(t, document(t, recording(func(g *httpopenapi.Group) {
		g.GET("/q", ok, httpopenapi.Accepts[struct {
			Limit int `json:"limit" query:"limit"`
		}]())
	})), http.MethodGet, "/q")

	parameter(t, get, openapi3.ParameterInQuery, "limit")
	assert.Nil(t, get.RequestBody)
}
