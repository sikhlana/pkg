// Package protobuf describes proto messages for httpopenapi by their protojson schema, built through
// proto/protoschema, so a documented route can accept and return proto messages. List Module once; without it, a
// route reaching a proto message fails startup.
package protobuf

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"

	"go.uber.org/fx"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoregistry"

	"go.saifmahmud.name/pkg/http/httpopenapi"
	"go.saifmahmud.name/pkg/proto/protoschema"
)

// refPrefix starts a reference to an OpenAPI component.
const refPrefix = "#/components/schemas/"

// descriptorsTag is the name tag the descriptor set is supplied under.
const descriptorsTag = `name:"httpopenapi/protobuf:descriptors"`

// Module plugs a Source into httpopenapi.SchemaGroup, for every documented server in the app, with the descriptor
// set AsDescriptors or WithDescriptors supplies when there is one. List it once.
var Module = fx.Module("httpopenapi/protobuf",
	httpopenapi.ProvideSchemaSource(NewSource),
)

// Params is NewSource's input.
type Params struct {
	fx.In

	// Descriptors are files built from a descriptor set that kept its source info, whose leading comments become
	// descriptions. Nil, or none in the graph, describes without comments.
	Descriptors *protoregistry.Files `name:"httpopenapi/protobuf:descriptors" optional:"true"`
}

// Source describes proto messages for httpopenapi: each as a component named by its full proto name, with its
// protojson schema as protoschema builds it, every enum value listed.
type Source struct {
	files *protoregistry.Files
}

// NewSource returns a Source over p's descriptor set.
func NewSource(p Params) *Source {
	return &Source{files: p.Descriptors}
}

// ForDocument returns a Describer with a protoschema Builder of its own, so one document's components never reach
// another's.
func (s *Source) ForDocument() httpopenapi.Describer {
	return &describer{builder: protoschema.New(protoschema.Options{RefPrefix: refPrefix, Comments: s.files})}
}

// AsDescriptors annotates v, a *protoregistry.Files or a constructor returning one, as the descriptor set Module's
// Source reads comments from. Wrap it in fx.Supply or fx.Provide.
func AsDescriptors(v any) any {
	return fx.Annotate(v, fx.ResultTags(descriptorsTag))
}

// WithDescriptors supplies the descriptor set Module's Source reads comments from.
func WithDescriptors(files *protoregistry.Files) fx.Option {
	return fx.Supply(AsDescriptors(files))
}

// describer is the Describer a Source returns for one document.
type describer struct {
	builder *protoschema.Builder
}

// Describes claims t when a pointer to it is a proto message, naming it by its full name.
func (d *describer) Describes(t reflect.Type) (string, bool) {
	m, ok := reflect.TypeAssert[proto.Message](reflect.New(t))

	if !ok {
		return "", false
	}

	return string(m.ProtoReflect().Descriptor().FullName()), true
}

// Describe returns t's object schema, or a well-known type's protojson shape, with the definitions it references.
func (d *describer) Describe(t reflect.Type) (httpopenapi.Schema, error) {
	m, ok := reflect.TypeAssert[proto.Message](reflect.New(t))

	if !ok {
		return httpopenapi.Schema{}, fmt.Errorf("%w: %s", ErrNotMessage, t)
	}

	md := m.ProtoReflect().Descriptor()
	name := string(md.FullName())
	body := d.builder.Message(md)
	defs := maps.Clone(d.builder.Definitions())

	if def, found := defs[name]; found {
		body = def

		delete(defs, name)
	}

	raw, err := encode(body)
	if err != nil {
		return httpopenapi.Schema{}, fmt.Errorf("encoding %s: %w", name, err)
	}

	components := make(map[string]json.RawMessage, len(defs))

	for n, def := range defs {
		if components[n], err = encode(def); err != nil {
			return httpopenapi.Schema{}, fmt.Errorf("encoding %s: %w", n, err)
		}
	}

	return httpopenapi.Schema{Body: raw, Components: components}, nil
}

// encode returns s, one of protoschema's schemas, as JSON, with each reference that carries other keywords, such as a field's description, moved
// into an allOf beside them, so the keywords survive kin-openapi, which writes only a reference's $ref.
func encode(s any) (json.RawMessage, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}

	var v any

	if err = json.Unmarshal(b, &v); err != nil {
		return nil, err
	}

	return json.Marshal(wrapRefs(v))
}

// wrapRefs returns v, a decoded schema, with every object holding $ref beside other keywords rewritten so the $ref
// sits alone inside an allOf.
func wrapRefs(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			v[k] = wrapRefs(e)
		}

		if ref, ok := v["$ref"]; ok && len(v) > 1 {
			delete(v, "$ref")
			v["allOf"] = []any{map[string]any{"$ref": ref}}
		}

		return v
	case []any:
		for i, e := range v {
			v[i] = wrapRefs(e)
		}

		return v
	default:
		return v
	}
}
