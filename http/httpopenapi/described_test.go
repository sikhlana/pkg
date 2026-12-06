package httpopenapi_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpopenapi"
)

// money is a struct a schema source describes, though it isn't a proto message. Its query tag would make it a
// parameter if it were reflected.
type money struct {
	Units int64 `json:"units" query:"units"`
}

// priced holds a described struct as a field.
type priced struct {
	Price money `json:"price"`
}

// moneySource describes money as a decimal string, counting how often it's asked.
type moneySource struct {
	calls map[reflect.Type]int
}

func (s *moneySource) ForDocument() httpopenapi.Describer {
	return moneyDescriber{calls: s.calls}
}

// moneyDescriber is moneySource's Describer.
type moneyDescriber struct {
	calls map[reflect.Type]int
}

func (moneyDescriber) Describes(t reflect.Type) (string, bool) {
	return "ext.Money", t == reflect.TypeFor[money]()
}

func (d moneyDescriber) Describe(t reflect.Type) (httpopenapi.Schema, error) {
	d.calls[t]++

	body, err := json.Marshal(map[string]any{"type": "string", "description": "A decimal amount."})

	return httpopenapi.Schema{Body: body}, err
}

func TestDescribedStructThatIsntAProtoMessage(t *testing.T) {
	t.Parallel()

	src := &moneySource{calls: map[reflect.Type]int{}}

	e := router(t, httpopenapi.Params{Sources: []httpopenapi.SchemaSource{src}}, recording(func(g *httpopenapi.Group) {
		g.POST("/charges", ok, httpopenapi.Accepts[money](), httpopenapi.Responds[money](http.StatusCreated))
		g.GET("/items", ok, httpopenapi.Responds[priced](http.StatusOK))
	}))

	doc := load(t, e, httpopenapi.DefaultPath)
	plainDoc := raw(t, e)

	assert.Equal(t, map[string]any{"type": "string", "description": "A decimal amount."},
		at(t, plainDoc, "components", "schemas", "ext.Money"))
	assert.Equal(t, map[string]any{"$ref": "#/components/schemas/ext.Money"},
		at(t, plainDoc, "components", "schemas", "httpopenapi_test.priced", "properties", "price"))

	op := operation(t, doc, http.MethodPost, "/charges")

	assert.Empty(t, op.Parameters)
	require.NotNil(t, op.RequestBody)
	assert.Equal(t, "#/components/schemas/ext.Money", op.RequestBody.Value.Content["application/json"].Schema.Ref)
	assert.Equal(t, map[reflect.Type]int{reflect.TypeFor[money](): 1}, src.calls)
}
