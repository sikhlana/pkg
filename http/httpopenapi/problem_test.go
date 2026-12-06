package httpopenapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpopenapi"
	"go.saifmahmud.name/pkg/http/httpproblem"
	"go.saifmahmud.name/pkg/http/httpvalidation"
)

// decoded returns v encoded as JSON and decoded into plain values, as a schema validates them.
func decoded(t *testing.T, v any) any {
	t.Helper()

	b, err := json.Marshal(v)
	require.NoError(t, err)

	var out any

	require.NoError(t, json.Unmarshal(b, &out))

	return out
}

// problemRef returns the component a problem+json response refers to.
func problemRef(t *testing.T, ref *openapi3.ResponseRef) string {
	t.Helper()

	require.NotNil(t, ref)

	mt := ref.Value.Content[httpproblem.ContentType]
	require.NotNil(t, mt)

	return mt.Schema.Ref
}

func TestProblemDefaultResponse(t *testing.T) {
	t.Parallel()

	op := operation(t, document(t, recording(func(g *httpopenapi.Group) {
		g.GET("/sites", ok, httpopenapi.Responds[site](http.StatusOK))
	})), http.MethodGet, "/sites")

	assert.Equal(t, "#/components/schemas/Problem", problemRef(t, op.Responses.Default()))
	assert.Nil(t, op.Responses.Status(http.StatusUnprocessableEntity))
}

func TestProblemSchemaMatchesTheEncoding(t *testing.T) {
	t.Parallel()

	doc := document(t)
	schema := component(t, doc, "Problem")

	full := httpproblem.Details{
		Type:       "https://example.com/problems/out-of-stock",
		Code:       "out_of_stock",
		Title:      "Out of stock",
		Status:     http.StatusConflict,
		Detail:     "Item 12 is out of stock.",
		Instance:   "/orders/7",
		Extensions: map[string]any{"traceId": "abc", "items": []int{12}},
	}

	require.NoError(t, schema.VisitJSON(decoded(t, full)))
	require.NoError(
		t,
		schema.VisitJSON(decoded(t, httpproblem.Details{Title: "Not Found", Status: http.StatusNotFound})),
	)
	require.Error(t, schema.VisitJSON(map[string]any{"title": "No status"}))
}

func TestProblemValidationResponse(t *testing.T) {
	t.Parallel()

	doc := document(t, recording(func(g *httpopenapi.Group) {
		g.POST("/sites", ok, httpopenapi.Accepts[site]())
	}))

	op := operation(t, doc, http.MethodPost, "/sites")

	assert.Equal(t, "#/components/schemas/ValidationProblem",
		problemRef(t, op.Responses.Status(http.StatusUnprocessableEntity)))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/sites", nil)
	verr := &httpvalidation.Error{Fields: []httpvalidation.FieldError{
		{Field: "host", In: httpvalidation.InBody, Rule: "required"},
		{Field: "page", In: httpvalidation.InQuery, Rule: "gte", Param: "1", Message: "too small"},
	}}

	require.NoError(t, component(t, doc, "ValidationProblem").VisitJSON(decoded(t, httpproblem.From(req, verr))))
}

func TestProblemRouteOverridesAStatus(t *testing.T) {
	t.Parallel()

	op := operation(t, document(t, recording(func(g *httpopenapi.Group) {
		g.POST(
			"/sites",
			ok,
			httpopenapi.Accepts[site](),
			httpopenapi.Responds[conflict](http.StatusUnprocessableEntity),
		)
	})), http.MethodPost, "/sites")

	assert.Equal(t, "#/components/schemas/httpopenapi_test.conflict",
		op.Responses.Status(http.StatusUnprocessableEntity).Value.Content["application/json"].Schema.Ref)
}
