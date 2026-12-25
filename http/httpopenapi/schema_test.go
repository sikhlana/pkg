package httpopenapi_test

import (
	"encoding/json"
	"net/http"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"

	"go.saifmahmud.name/pkg/http/httpopenapi"
	"go.saifmahmud.name/pkg/http/httprouter"
)

// named is a struct with a described field, an untagged one and one left out.
type named struct {
	SiteID  string `json:"siteId" description:"The site."`
	Note    string
	Skipped string `json:"-"`
}

// pointers has pointer fields with and without omitempty, and a pointer to a struct.
type pointers struct {
	Note *string `json:"note"`
	Tag  *string `json:"tag,omitempty"`
	Site *site   `json:"site"`
	Zero *site   `json:"zero,omitzero" description:"A site."`
}

// bound is a struct with a param field, used both as a request and as a response.
type bound struct {
	ID   string `param:"id"`
	Name string `           json:"name"`
	Host string `           json:"host"`
}

// conflict is a response type used once per route in TestSchemaSeveralStatuses.
type conflict struct {
	Reason string `json:"reason"`
}

func TestSchemaNamesAndDescriptions(t *testing.T) {
	t.Parallel()

	doc := document(t, recording(func(g *httpopenapi.Group) {
		g.POST("/named", ok, httpopenapi.Accepts[named]())
	}))

	schema := component(t, doc, "httpopenapi_test.named")

	assert.ElementsMatch(t, []string{"siteId", "Note"}, keys(schema.Properties))
	assert.Equal(t, "The site.", schema.Properties["siteId"].Value.Description)
	assert.Equal(t, "#/components/schemas/httpopenapi_test.named",
		operation(t, doc, http.MethodPost, "/named").RequestBody.Value.Content["application/json"].Schema.Ref)
}

func TestSchemaPointerFields(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/pointers", ok, httpopenapi.Responds[pointers](http.StatusOK))
	}))

	load(t, e, httpopenapi.DefaultPath)

	body := get(t, e, httpopenapi.DefaultPath, nil).Body.String()
	props := at(t, raw(t, e), "components", "schemas", "httpopenapi_test.pointers", "properties")

	assert.Equal(t, map[string]any{"type": []any{"string", "null"}}, at(t, props, "note"))
	assert.Equal(t, map[string]any{"type": "string"}, at(t, props, "tag"))
	assert.Equal(t, map[string]any{"anyOf": []any{
		map[string]any{"$ref": "#/components/schemas/httpopenapi_test.site"},
		map[string]any{"type": "null"},
	}}, at(t, props, "site"))
	assert.Equal(t, map[string]any{
		"allOf":       []any{map[string]any{"$ref": "#/components/schemas/httpopenapi_test.site"}},
		"description": "A site.",
	}, at(t, props, "zero"))
	assert.NotContains(t, at(t, raw(t, e), "components", "schemas", "httpopenapi_test.pointers"), "required")
	assert.NotContains(t, body, "nullable")
}

func TestSchemaOneShapeBothWays(t *testing.T) {
	t.Parallel()

	request := func(g *httpopenapi.Group) { g.POST("/in", ok, httpopenapi.Accepts[pointers]()) }
	response := func(g *httpopenapi.Group) { g.GET("/out", ok, httpopenapi.Responds[pointers](http.StatusOK)) }

	shape := func(first, second func(g *httpopenapi.Group)) any {
		e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
			first(g)
			second(g)
		}))

		return at(t, raw(t, e), "components", "schemas", "httpopenapi_test.pointers")
	}

	assert.Equal(t, shape(request, response), shape(response, request))
}

func TestSchemaSeveralStatuses(t *testing.T) {
	t.Parallel()

	doc := document(t, recording(func(g *httpopenapi.Group) {
		g.POST("/sites", ok,
			httpopenapi.Responds[site](http.StatusCreated),
			httpopenapi.Responds[conflict](http.StatusConflict),
			httpopenapi.RespondsEmpty(http.StatusNoContent),
		)
	}))

	responses := operation(t, doc, http.MethodPost, "/sites").Responses

	assert.Equal(t, "#/components/schemas/httpopenapi_test.site",
		responses.Status(http.StatusCreated).Value.Content["application/json"].Schema.Ref)
	assert.Equal(t, "#/components/schemas/httpopenapi_test.conflict",
		responses.Status(http.StatusConflict).Value.Content["application/json"].Schema.Ref)
	assert.Empty(t, responses.Status(http.StatusNoContent).Value.Content)
	assert.Equal(t, "No Content", *responses.Status(http.StatusNoContent).Value.Description)
}

func TestSchemaSharedTypeOnce(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/a", ok, httpopenapi.Responds[site](http.StatusOK))
		g.GET("/b", ok, httpopenapi.Responds[[]site](http.StatusOK))
	}))

	doc := raw(t, e)
	ref := map[string]any{"$ref": "#/components/schemas/httpopenapi_test.site"}

	assert.Equal(t, ref, at(t, doc, "paths", "/a", "get", "responses", "200", "content", "application/json", "schema"))
	assert.Equal(
		t,
		ref,
		at(t, doc, "paths", "/b", "get", "responses", "200", "content", "application/json", "schema", "items"),
	)
	assert.Equal(
		t,
		1,
		strings.Count(get(t, e, httpopenapi.DefaultPath, nil).Body.String(), `"httpopenapi_test.site":{`),
	)
}

func TestSchemaRequestWithBindingFieldsInlined(t *testing.T) {
	t.Parallel()

	accept := func(g *httpopenapi.Group) { g.PATCH("/sites/:id", ok, httpopenapi.Accepts[bound]()) }
	respond := func(g *httpopenapi.Group) { g.GET("/sites", ok, httpopenapi.Responds[bound](http.StatusOK)) }

	for name, order := range map[string][]func(g *httpopenapi.Group){
		"request first":  {accept, respond},
		"response first": {respond, accept},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
				for _, register := range order {
					register(g)
				}
			}))

			load(t, e, httpopenapi.DefaultPath)

			doc := raw(t, e)
			body := at(t, doc, "paths", "/sites/{id}", "patch", "requestBody", "content", "application/json", "schema")

			assert.ElementsMatch(t, []string{"name", "host"}, keys(at(t, body, "properties")))
			assert.NotContains(t, body, "$ref")
			assert.Equal(t, map[string]any{"$ref": "#/components/schemas/httpopenapi_test.bound"},
				at(t, doc, "paths", "/sites", "get", "responses", "200", "content", "application/json", "schema"))
			assert.ElementsMatch(t, []string{"ID", "name", "host"},
				keys(at(t, doc, "components", "schemas", "httpopenapi_test.bound", "properties")))
		})
	}
}

func TestSchemaUndescribableTypeFailsStartup(t *testing.T) {
	t.Parallel()

	for name, register := range map[string]func(g *httpopenapi.Group){
		"channel": func(g *httpopenapi.Group) { g.GET("/events", ok, httpopenapi.Responds[chan int](http.StatusOK)) },
		"func":    func(g *httpopenapi.Group) { g.GET("/events", ok, httpopenapi.Responds[func()](http.StatusOK)) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, _, err := standalone(httpopenapi.Params{}, recording(register))

			require.ErrorIs(t, err, httprouter.ErrRouteRegistration)
			require.ErrorIs(t, err, httpopenapi.ErrUndescribableType)
			require.ErrorContains(t, err, "GET /events")
		})
	}
}

// forest is a map of itself.
type forest map[string]forest

// nest is a slice of itself.
type nest []nest

// rows and cells refer to each other.
type (
	rows  []cells
	cells map[string]rows
)

// planted has a field whose type is a map of itself.
type planted struct {
	Forest forest `json:"forest"`
}

func TestSchemaTypeOfItselfFailsStartup(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		option httpopenapi.RouteOption
		typ    string
	}{
		"map response": {
			option: httpopenapi.Responds[forest](http.StatusOK),
			typ:    "httpopenapi_test.forest",
		},
		"slice in a slice response": {
			option: httpopenapi.Responds[[]nest](http.StatusOK),
			typ:    "httpopenapi_test.nest",
		},
		"field in a request": {
			option: httpopenapi.Accepts[planted](),
			typ:    "httpopenapi_test.forest",
		},
		"embedded field in a request": {
			option: httpopenapi.Accepts[struct{ planted }](),
			typ:    "httpopenapi_test.forest",
		},
		"query field": {
			option: httpopenapi.Accepts[struct {
				Nest nest `query:"nest"`
			}](),
			typ: "httpopenapi_test.nest",
		},
		"slice and map": {
			option: httpopenapi.Responds[rows](http.StatusOK),
			typ:    "httpopenapi_test.rows",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, _, err := standalone(httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
				g.POST("/trees", ok, tt.option)
			}))

			require.ErrorIs(t, err, httprouter.ErrRouteRegistration)
			require.ErrorIs(t, err, httpopenapi.ErrUndescribableType)
			require.ErrorContains(t, err, "POST /trees")
			require.ErrorContains(t, err, tt.typ)
		})
	}
}

// dir is a map of a struct that has a field of that map type.
type dir map[string]entry

// entry is the struct dir holds.
type entry struct {
	Dir dir `json:"dir"`
}

func TestSchemaCycleThroughNamedStruct(t *testing.T) {
	t.Parallel()

	ref := map[string]any{"$ref": "#/components/schemas/httpopenapi_test.entry"}

	for name, tt := range map[string]struct {
		option httpopenapi.RouteOption
		want   any
	}{
		"from the map": {
			option: httpopenapi.Responds[dir](http.StatusOK),
			want:   map[string]any{"type": "object", "additionalProperties": ref},
		},
		"from the struct": {
			option: httpopenapi.Responds[entry](http.StatusOK),
			want:   ref,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
				g.GET("/dir", ok, tt.option)
			}))

			load(t, e, httpopenapi.DefaultPath)

			doc := raw(t, e)

			assert.Equal(t, tt.want,
				at(t, doc, "paths", "/dir", "get", "responses", "200", "content", "application/json", "schema"))
			assert.Equal(t, ref, at(t, doc, "components", "schemas", "httpopenapi_test.entry", "properties", "dir",
				"additionalProperties"))
		})
	}
}

func TestSchemaSkippedFieldOfItself(t *testing.T) {
	t.Parallel()

	type pruned struct {
		Name   string `json:"name"`
		Forest forest `json:"-"`
	}

	doc := document(t, recording(func(g *httpopenapi.Group) {
		g.GET("/pruned", ok, httpopenapi.Responds[pruned](http.StatusOK))
	}))

	assert.Equal(t, []string{"name"}, keys(component(t, doc, "httpopenapi_test.pruned").Properties))
}

// lattice is a slice of arrays of itself.
type lattice [][2]lattice

func TestSchemaSliceOfArraysOfItself(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/lattice", ok, httpopenapi.Responds[lattice](http.StatusOK))
	}))

	load(t, e, httpopenapi.DefaultPath)

	assert.Equal(t, map[string]any{"type": "array", "items": map[string]any{}},
		at(t, raw(t, e), "paths", "/lattice", "get", "responses", "200", "content", "application/json", "schema"))
}

func TestSchemaComponentClashFailsStartup(t *testing.T) {
	t.Parallel()

	first := func(g *httpopenapi.Group) {
		type dup struct {
			A string `json:"a"`
		}

		g.GET("/a", ok, httpopenapi.Responds[dup](http.StatusOK))
	}

	second := func(g *httpopenapi.Group) {
		type dup struct {
			B string `json:"b"`
		}

		g.GET("/b", ok, httpopenapi.Responds[dup](http.StatusOK))
	}

	_, _, err := standalone(httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		first(g)
		second(g)
	}))

	require.ErrorIs(t, err, httprouter.ErrRouteRegistration)
	require.ErrorIs(t, err, httpopenapi.ErrComponentClash)
	require.ErrorContains(
		t,
		err,
		`"httpopenapi_test.dup" for httpopenapi_test.dup, from GET /a, and httpopenapi_test.dup, from GET /b`,
	)
}

// stubSource describes every proto message as an object naming its Go type, standing in for the protobuf subpackage.
type stubSource struct{}

func (stubSource) ForDocument() httpopenapi.Describer {
	return stubDescriber{}
}

// stubDescriber is stubSource's Describer.
type stubDescriber struct{}

func (stubDescriber) Describes(t reflect.Type) (string, bool) {
	if _, ok := reflect.PointerTo(t).MethodByName("ProtoReflect"); !ok {
		return "", false
	}

	return "stub." + t.Name(), true
}

func (stubDescriber) Describe(t reflect.Type) (httpopenapi.Schema, error) {
	body, err := json.Marshal(map[string]any{"type": "object", "description": t.String()})

	return httpopenapi.Schema{Body: body}, err
}

// holder is a struct whose fields reach generated messages with a oneof and recursion.
type holder struct {
	Value  *structpb.Value   `json:"value"`
	Values []*structpb.Value `json:"values"`
	Struct *structpb.Struct  `json:"struct"`
}

func TestSchemaWalksGeneratedMessages(t *testing.T) {
	t.Parallel()

	e := router(
		t,
		httpopenapi.Params{Sources: []httpopenapi.SchemaSource{stubSource{}}},
		recording(func(g *httpopenapi.Group) {
			g.GET("/value", ok, httpopenapi.Responds[*structpb.Value](http.StatusOK))
			g.GET("/holder", ok, httpopenapi.Responds[holder](http.StatusOK))
		}),
	)

	doc := load(t, e, httpopenapi.DefaultPath)

	assert.Equal(t, "structpb.Value", component(t, doc, "stub.Value").Description)
	assert.Equal(t, "structpb.Struct", component(t, doc, "stub.Struct").Description)
	assert.Equal(t, "#/components/schemas/stub.Value",
		component(t, doc, "httpopenapi_test.holder").Properties["values"].Value.Items.Ref)
}

// keys returns the keys of m, a map with string keys, or of a decoded JSON object.
func keys(m any) []string {
	var out []string

	switch m := m.(type) {
	case map[string]any:
		for k := range m {
			out = append(out, k)
		}
	default:
		for _, k := range reflect.ValueOf(m).MapKeys() {
			out = append(out, k.String())
		}
	}

	return out
}

// fakeMessage looks like a proto message to the core, its pointer having a ProtoReflect method, with the JSON
// methods a JSON plugin generates.
type fakeMessage struct {
	Name string `json:"name"`
}

func (*fakeMessage) ProtoReflect() struct{} { return struct{}{} }

func (m *fakeMessage) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]string{"name": m.Name})
}

func (m *fakeMessage) UnmarshalJSON(b []byte) error {
	var v map[string]string

	err := json.Unmarshal(b, &v)
	m.Name = v["name"]

	return err
}

// bareMessage looks like a proto message to the core, without JSON methods, as protoc-gen-go generates one.
type bareMessage struct {
	Name string `json:"name"`
}

func (*bareMessage) ProtoReflect() struct{} { return struct{}{} }

// marshalOnly looks like a proto message with MarshalJSON but no UnmarshalJSON.
type marshalOnly struct {
	Name string `json:"name"`
}

func (*marshalOnly) ProtoReflect() struct{} { return struct{}{} }

func (m *marshalOnly) MarshalJSON() ([]byte, error) { return json.Marshal(m.Name) }

func TestSchemaNestedProtoNeedsJSONMethods(t *testing.T) {
	t.Parallel()

	src := []httpopenapi.SchemaSource{stubSource{}}

	for name, option := range map[string]httpopenapi.RouteOption{
		"slice response":     httpopenapi.Responds[[]*bareMessage](http.StatusOK),
		"map response":       httpopenapi.Responds[map[string]bareMessage](http.StatusOK),
		"field in a request": httpopenapi.Accepts[struct{ Message *bareMessage }](),
		"unmarshal missing":  httpopenapi.Accepts[[]marshalOnly](),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, _, err := standalone(httpopenapi.Params{Sources: src}, recording(func(g *httpopenapi.Group) {
				g.POST("/messages", ok, option)
			}))

			require.ErrorIs(t, err, httpopenapi.ErrNestedProtoWithoutJSON)
			require.ErrorContains(t, err, "POST /messages")
			require.ErrorContains(t, err, "stub.")
		})
	}

	doc := load(t, router(t, httpopenapi.Params{Sources: src}, recording(func(g *httpopenapi.Group) {
		g.POST("/top", ok, httpopenapi.Accepts[*bareMessage](), httpopenapi.Responds[bareMessage](http.StatusOK))
		g.GET("/marshal", ok, httpopenapi.Responds[[]marshalOnly](http.StatusOK))
		g.POST("/both", ok, httpopenapi.Accepts[[]*fakeMessage](), httpopenapi.Responds[[]*fakeMessage](http.StatusOK))
	})), httpopenapi.DefaultPath)

	assert.Equal(t, []string{"/both", "/marshal", "/top"}, paths(doc))
}

// withMessage is a struct with a proto field.
type withMessage struct {
	Message *fakeMessage `json:"message"`
}

func TestSchemaProtoNotPluggedInFailsStartup(t *testing.T) {
	t.Parallel()

	for name, option := range map[string]httpopenapi.RouteOption{
		"route type":   httpopenapi.Responds[*fakeMessage](http.StatusOK),
		"slice":        httpopenapi.Responds[[]fakeMessage](http.StatusOK),
		"nested field": httpopenapi.Responds[withMessage](http.StatusOK),
		"request":      httpopenapi.Accepts[fakeMessage](),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, _, err := standalone(httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
				g.POST("/messages", ok, option)
			}))

			require.ErrorIs(t, err, httprouter.ErrRouteRegistration)
			require.ErrorIs(t, err, httpopenapi.ErrNotPluggedIn)
			require.ErrorContains(t, err, "POST /messages")
			require.ErrorContains(t, err, "httpopenapi_test.fakeMessage")
		})
	}
}

// owner is reached from an accepted struct and also returned; its own param field isn't the request's.
type owner struct {
	ID   string `param:"id"`
	Name string `           json:"name"`
}

// ownedRequest has a param field and a nested struct with a param field of the same name and tag.
type ownedRequest struct {
	ID    string `param:"id"`
	Owner owner  `           json:"owner"`
}

func TestSchemaNestedTypeKeepsItsBindingFields(t *testing.T) {
	t.Parallel()

	accept := func(g *httpopenapi.Group) { g.PUT("/r/:id", ok, httpopenapi.Accepts[ownedRequest]()) }
	respond := func(g *httpopenapi.Group) { g.GET("/o", ok, httpopenapi.Responds[owner](http.StatusOK)) }

	for name, order := range map[string][]func(g *httpopenapi.Group){
		"request first":  {accept, respond},
		"response first": {respond, accept},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
				for _, register := range order {
					register(g)
				}
			}))

			load(t, e, httpopenapi.DefaultPath)

			doc := raw(t, e)
			body := at(t, doc, "paths", "/r/{id}", "put", "requestBody", "content", "application/json", "schema")

			assert.Equal(t, []string{"owner"}, keys(at(t, body, "properties")))
			assert.ElementsMatch(t, []string{"ID", "name"},
				keys(at(t, doc, "components", "schemas", "httpopenapi_test.owner", "properties")))
		})
	}
}

// tree is a recursive request type with a binding field.
type tree struct {
	ID       string `param:"id"`
	Children []tree `           json:"children"`
}

func TestSchemaRecursiveRequestWithBindingField(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.PUT("/t/:id", ok, httpopenapi.Accepts[tree]())
	}))

	load(t, e, httpopenapi.DefaultPath)

	doc := raw(t, e)
	body := at(t, doc, "paths", "/t/{id}", "put", "requestBody", "content", "application/json", "schema")

	assert.Equal(t, []string{"children"}, keys(at(t, body, "properties")))
	assert.Equal(
		t,
		map[string]any{"$ref": "#/components/schemas/httpopenapi_test.tree"},
		at(t, body, "properties", "children", "items"),
	)
	assert.ElementsMatch(t, []string{"ID", "children"},
		keys(at(t, doc, "components", "schemas", "httpopenapi_test.tree", "properties")))
}

// countingSource is a stubSource that counts how often each type is described.
type countingSource struct {
	counts map[reflect.Type]int
}

func (s *countingSource) ForDocument() httpopenapi.Describer {
	return countingDescriber{counts: s.counts}
}

// countingDescriber is countingSource's Describer.
type countingDescriber struct {
	stubDescriber

	counts map[reflect.Type]int
}

func (d countingDescriber) Describe(t reflect.Type) (httpopenapi.Schema, error) {
	d.counts[t]++

	return d.stubDescriber.Describe(t)
}

// messageRequest is an accepted struct with a binding field and a proto field.
type messageRequest struct {
	ID      string       `param:"id"`
	Message *fakeMessage `           json:"message"`
}

func TestSchemaDescribesEachTypeOnce(t *testing.T) {
	t.Parallel()

	src := &countingSource{counts: map[reflect.Type]int{}}

	load(
		t,
		router(t, httpopenapi.Params{Sources: []httpopenapi.SchemaSource{src}}, recording(func(g *httpopenapi.Group) {
			g.PUT("/m/:id", ok, httpopenapi.Accepts[messageRequest]())
			g.PATCH(
				"/m/:id",
				ok,
				httpopenapi.Accepts[messageRequest](),
				httpopenapi.Responds[*fakeMessage](http.StatusOK),
			)
			g.GET("/m", ok, httpopenapi.Responds[withMessage](http.StatusOK))
		})),
		httpopenapi.DefaultPath,
	)

	assert.Equal(t, map[reflect.Type]int{reflect.TypeFor[fakeMessage](): 1}, src.counts)
}

// collections has nil-able slices and maps, with and without omitempty, and a nullable enum.
type collections struct {
	Tags   []string       `json:"tags"`
	Opt    []string       `json:"opt,omitempty"`
	Raw    []byte         `json:"raw"`
	Counts map[string]int `json:"counts"`
	Status *string        `json:"status"        validate:"oneof=a b"`
}

func TestSchemaNilCollectionsAllowNull(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/c", ok, httpopenapi.Responds[collections](http.StatusOK))
	}))

	doc := load(t, e, httpopenapi.DefaultPath)
	props := at(t, raw(t, e), "components", "schemas", "httpopenapi_test.collections", "properties")

	assert.Equal(t, []any{"array", "null"}, at(t, props, "tags", "type"))
	assert.Equal(t, "array", at(t, props, "opt", "type"))
	assert.Equal(t, []any{"string", "null"}, at(t, props, "raw", "type"))
	assert.Equal(t, []any{"object", "null"}, at(t, props, "counts", "type"))
	assert.Equal(t, []any{"a", "b", nil}, at(t, props, "status", "enum"))

	schema := component(t, doc, "httpopenapi_test.collections")

	require.NoError(t, schema.VisitJSON(decoded(t, collections{})))
	require.NoError(t, schema.VisitJSON(map[string]any{"status": "a", "tags": []any{"x"}}))
	require.Error(t, schema.VisitJSON(map[string]any{"status": "c"}))
}

// quotedID has an integer the json string option writes as a quoted string.
type quotedID struct {
	ID   int64  `json:"id,string" validate:"gte=1"`
	Name string `json:"name"`
}

func TestSchemaJSONStringOption(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.POST("/q", ok, httpopenapi.Accepts[quotedID](), httpopenapi.Responds[quotedID](http.StatusOK))
	}))

	doc := load(t, e, httpopenapi.DefaultPath)
	want := map[string]any{"type": "string", "format": "int64"}

	assert.Equal(t, want, at(t, raw(t, e), "components", "schemas", "httpopenapi_test.quotedID", "properties", "id"))

	body := operation(t, doc, http.MethodPost, "/q").RequestBody.Value.Content["application/json"].Schema.Value

	require.NoError(t, body.VisitJSON(decoded(t, quotedID{ID: 12, Name: "a"})))
	require.Error(t, body.VisitJSON(map[string]any{"id": 12.0}))
}

// textID encodes itself as text, as uuid.UUID does.
type textID [4]byte

func (id textID) MarshalText() ([]byte, error) { return []byte("id"), nil }

func (id *textID) UnmarshalText([]byte) error { return nil }

// opaque encodes itself as JSON of a shape reflection can't know.
type opaque struct {
	Hidden int
}

func (opaque) MarshalJSON() ([]byte, error) { return []byte(`{"any":"thing"}`), nil }

// both encodes itself through MarshalJSON, which encoding/json prefers to its MarshalText.
type both struct{}

func (both) MarshalJSON() ([]byte, error) { return []byte(`null`), nil }

func (both) MarshalText() ([]byte, error) { return []byte("x"), nil }

// encoded has fields that encode themselves.
type encoded struct {
	Addr   netip.Addr  `json:"addr"`
	Maybe  *netip.Addr `json:"maybe"`
	ID     textID      `json:"id"`
	Blob   opaque      `json:"blob"`
	Either both        `json:"either"`
}

func TestSchemaTypesThatEncodeThemselves(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.POST("/e", ok, httpopenapi.Accepts[encoded](), httpopenapi.Responds[encoded](http.StatusOK))
		g.GET("/addr", ok, httpopenapi.Responds[netip.Addr](http.StatusOK))
	}))

	load(t, e, httpopenapi.DefaultPath)

	doc := raw(t, e)
	props := at(t, doc, "components", "schemas", "httpopenapi_test.encoded", "properties")

	assert.Equal(t, map[string]any{"type": "string"}, at(t, props, "addr"))
	assert.Equal(t, map[string]any{"type": []any{"string", "null"}}, at(t, props, "maybe"))
	assert.Equal(t, map[string]any{"type": "string"}, at(t, props, "id"))
	assert.Equal(t, map[string]any{}, at(t, props, "blob"))
	assert.Equal(t, map[string]any{}, at(t, props, "either"))
	assert.Equal(t, map[string]any{"$ref": "#/components/schemas/httpopenapi_test.encoded"},
		at(t, doc, "paths", "/e", "post", "requestBody", "content", "application/json", "schema"))
	assert.Equal(t, map[string]any{"type": "string"},
		at(t, doc, "paths", "/addr", "get", "responses", "200", "content", "application/json", "schema"))
	assert.NotContains(t, at(t, doc, "components", "schemas"), "netip.Addr")
	assert.NotContains(t, at(t, doc, "components", "schemas"), "httpopenapi_test.opaque")
}

// page is a generic response type.
type page[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next"`
}

// node is a recursive generic type.
type node[T any] struct {
	Value    T         `json:"value"`
	Children []node[T] `json:"children"`
}

func TestSchemaGenericInstancesAreComponents(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/a", ok, httpopenapi.Responds[page[site]](http.StatusOK))
		g.GET("/b", ok, httpopenapi.Responds[page[site]](http.StatusOK))
		g.GET("/tree", ok, httpopenapi.Responds[node[site]](http.StatusOK))
	}))

	load(t, e, httpopenapi.DefaultPath)

	doc := raw(t, e)
	ref := map[string]any{"$ref": "#/components/schemas/httpopenapi_test.page_httpopenapi_test.site"}

	assert.Equal(t, ref, at(t, doc, "paths", "/a", "get", "responses", "200", "content", "application/json", "schema"))
	assert.Equal(t, ref, at(t, doc, "paths", "/b", "get", "responses", "200", "content", "application/json", "schema"))
	assert.Equal(
		t,
		map[string]any{"$ref": "#/components/schemas/httpopenapi_test.site"},
		at(
			t,
			doc,
			"components",
			"schemas",
			"httpopenapi_test.page_httpopenapi_test.site",
			"properties",
			"items",
			"items",
		),
	)

	tree := map[string]any{"$ref": "#/components/schemas/httpopenapi_test.node_httpopenapi_test.site"}

	assert.Equal(
		t,
		tree,
		at(t, doc, "paths", "/tree", "get", "responses", "200", "content", "application/json", "schema"),
	)
	assert.Equal(
		t,
		tree,
		at(
			t,
			doc,
			"components",
			"schemas",
			"httpopenapi_test.node_httpopenapi_test.site",
			"properties",
			"children",
			"items",
		),
	)
}

// selfTree is a recursive type that encodes itself.
type selfTree struct {
	Children []selfTree
}

func (selfTree) MarshalJSON() ([]byte, error) { return []byte(`[]`), nil }

// textTree is a recursive type that encodes itself as text, reached through a pointer.
type textTree struct {
	Parent *textTree
}

func (*textTree) MarshalText() ([]byte, error) { return []byte("root"), nil }

func TestSchemaRecursiveTypeThatEncodesItselfLeavesUnnamedStructsAlone(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/tree", ok, httpopenapi.Responds[selfTree](http.StatusOK))
		g.GET("/text", ok, httpopenapi.Responds[[]textTree](http.StatusOK))
		g.GET("/anon", ok, httpopenapi.Responds[struct {
			Inner struct {
				A string `json:"a"`
			} `json:"inner"`
		}](http.StatusOK))
	}))

	load(t, e, httpopenapi.DefaultPath)

	doc := raw(t, e)
	content := func(path string) any {
		return at(t, doc, "paths", path, "get", "responses", "200", "content", "application/json", "schema")
	}

	assert.Equal(t, map[string]any{}, content("/tree"))
	assert.Equal(t, map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, content("/text"))
	assert.Equal(t, map[string]any{"type": "string"}, at(t, content("/anon"), "properties", "inner", "properties", "a"))
	assert.NotContains(t, get(t, e, httpopenapi.DefaultPath, nil).Body.String(), "~self")
}
