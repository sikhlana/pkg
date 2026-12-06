package httpopenapi

import (
	"encoding/json"
	"reflect"

	"go.uber.org/fx"
)

// SchemaGroup is the fx group tag schema sources are plugged in through. ProvideServer collects it for every
// documented server, and ProvideSchemaSource registers into it.
const SchemaGroup = `group:"httpopenapi:schema"`

// SchemaSource describes Go types the core can't, such as proto messages, which the protobuf subpackage describes by
// their protojson schema. ForDocument is called once per Document, so a source keeps no per-document state itself.
type SchemaSource interface {
	// ForDocument returns the Describer one Document uses for its whole life. A Document is built at startup and
	// records its routes from one goroutine, so a Describer needn't be safe for concurrent use.
	ForDocument() Describer
}

// Describer describes the types it claims for one Document.
type Describer interface {
	// Describes reports whether the describer claims t, a struct type with pointers removed, and the component name
	// t is listed under, such as a proto message's full name.
	Describes(t reflect.Type) (name string, ok bool)

	// Describe returns t's schema. It's called once for each type Describes claims.
	Describe(t reflect.Type) (Schema, error)
}

// Schema is a described type's JSON Schema, draft 2020-12, as OpenAPI 3.1 takes it. A reference to a component is
// "#/components/schemas/" followed by its name.
type Schema struct {
	// Body is the type's own schema, listed as its component.
	Body json.RawMessage

	// Components are the further components Body references, by name. A name the document already lists for the same
	// kind of type keeps the first schema given for it.
	Components map[string]json.RawMessage
}

// ProvideSchemaSource plugs the schema source constructor builds from the graph into SchemaGroup. constructor can
// take any parameters fx can supply, and returns any type that implements SchemaSource, optionally followed by an
// error. A constructor that returns a nil SchemaSource plugs in nothing.
func ProvideSchemaSource(constructor any) fx.Option {
	return fx.Provide(fx.Annotate(constructor, fx.As(new(SchemaSource)), fx.ResultTags(SchemaGroup)))
}
