package httpopenapi_test

import (
	"net/http"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpopenapi"
)

// innerPage is embedded in shadowingQuery, whose own limit shadows its one.
type innerPage struct {
	Limit int `query:"limit" validate:"lte=100"`
}

// shadowingQuery's limit is shallower than innerPage's, so it wins, as in Echo's binder.
type shadowingQuery struct {
	innerPage

	Limit int    `query:"limit" validate:"lte=10"`
	Name  string `                                json:"name"`
}

// innerCount is embedded in shadowingFirst after its own count, an integer where the outer one is a string.
type innerCount struct {
	Count int `json:"count" validate:"gte=5"`
}

// shadowingFirst declares its count before embedding innerCount, so openapi3gen walks the hidden field last.
type shadowingFirst struct {
	Count string `json:"count" validate:"max=3"`

	innerCount
}

// innerName is embedded in shadowingBody, whose own name shadows its one.
type innerName struct {
	Name string `json:"name" validate:"max=1"`
}

// shadowingBody's name is shallower than innerName's, so it wins, as in encoding/json.
type shadowingBody struct {
	innerName

	Name string `json:"name" validate:"min=3"`
}

// tieA and tieB are embedded side by side, each with a field named Code, tagged in one and not the other.
type tieA struct {
	Code string `json:"Code" validate:"len=2"`
}

// tieB has an untagged Code, which tieA's tagged one beats at the same depth.
type tieB struct {
	Code string
}

// tieC and tieD both tag their field code at the same depth, so encoding/json drops both.
type tieC struct {
	Code string `json:"code"`
}

// tieD ties with tieC.
type tieD struct {
	Code string `json:"code"`
}

// ties embeds the tie structs.
type ties struct {
	tieA
	tieB
}

// droppedTies embeds two structs whose tagged fields tie.
type droppedTies struct {
	tieC
	tieD //nolint:govet // The repeated json tag is the tie under test, which encoding/json resolves by dropping both.

	Other string `json:"other"`
}

func TestShallowerQueryFieldWins(t *testing.T) {
	t.Parallel()

	op := operation(t, document(t, recording(func(g *httpopenapi.Group) {
		g.GET("/q", ok, httpopenapi.Accepts[shadowingQuery]())
	})), http.MethodGet, "/q")

	require.Len(t, op.Parameters, 1)

	limit := parameter(t, op, openapi3.ParameterInQuery, "limit")

	assert.InDelta(t, 10.0, *limit.Schema.Value.Max, 0)
}

func TestShallowerBodyFieldWins(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.POST("/b", ok, httpopenapi.Accepts[shadowingBody]())
		g.POST("/ties", ok, httpopenapi.Accepts[ties]())
		g.POST("/dropped", ok, httpopenapi.Accepts[droppedTies]())
		g.POST("/first", ok, httpopenapi.Accepts[shadowingFirst]())
	}))

	load(t, e, httpopenapi.DefaultPath)

	schemas := at(t, raw(t, e), "components", "schemas")

	assert.Equal(t, map[string]any{"type": "string", "minLength": 3.0},
		at(t, schemas, "httpopenapi_test.shadowingBody", "properties", "name"))
	assert.Equal(t, map[string]any{"Code": map[string]any{"type": "string", "minLength": 2.0, "maxLength": 2.0}},
		at(t, schemas, "httpopenapi_test.ties", "properties"))
	assert.Equal(t, []string{"other"}, keys(at(t, schemas, "httpopenapi_test.droppedTies", "properties")))
	assert.Equal(t, map[string]any{"type": "string", "maxLength": 3.0},
		at(t, schemas, "httpopenapi_test.shadowingFirst", "properties", "count"))
}
