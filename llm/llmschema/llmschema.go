// Package llmschema builds the JSON schemas a structured-output LLM call needs: generated strict
// from the Go type the answer parses into, or made strict from a fragment published elsewhere,
// constrained at runtime, cut down to the wire form one provider accepts, and used to validate the
// answer against every constraint the wire form dropped. Its protobuf subpackage does the same for
// proto messages.
package llmschema

import (
	"encoding"
	"encoding/json/v2"
	"fmt"
	"maps"
	"net"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/invopop/jsonschema"
)

// schemaProvider and schemaAliaser are the methods by which a type supplies its own schema to the
// reflector, or another type to reflect in its place.
type (
	schemaProvider interface{ JSONSchema() *jsonschema.Schema }
	schemaAliaser  interface{ JSONSchemaAlias() any }

	// propertyAliaser names, per property, a value whose type the reflector reflects in place of
	// the field's.
	propertyAliaser interface{ JSONSchemaProperty(prop string) any }

	// schemaExtender changes the schema the reflector made for the type.
	schemaExtender interface{ JSONSchemaExtend(s *jsonschema.Schema) }
)

// Reflect returns the [jsonschema.Schema] of T, fully inlined with no $ref, $schema or $id, and
// strict when returned: every object closed, every property required, and a field tagged omitempty
// or omitzero made nullable, as anyOf with null and its description and limits on the non-null
// branch. A field tagged jsonschema:"required", and a pointer field without omitempty or omitzero,
// stay required and non-null. Every constraint the jsonschema struct tags declare is kept, including
// those a provider drops on the wire, so [Validate] enforces them. A type with a MarshalText method
// and no schema of its own, such as [net/netip.Addr], is a string, as encoding/json writes it, which
// its JSONSchemaExtend method can add to, such as an enum of its values.
//
// Each call reflects afresh and returns a schema no other call shares, so the caller can constrain
// it freely. It fails with [ErrRecursiveType] when T refers to itself, with [ErrOpenObject] when T
// holds a map, an any value or another node strict mode can't close, with [ErrCustomMarshaler] on a
// type with a MarshalJSON or MarshalJSONTo method and no JSONSchema or JSONSchemaAlias method, and
// with [ErrUnsupportedKeyword] on a keyword outside llmschema's allowlist, such as the
// contentEncoding a []byte field reflects to, or a $ref or nested $defs in a schema a type supplies.
func Reflect[T any]() (*jsonschema.Schema, error) {
	t := reflect.TypeFor[T]()

	if err := checkRecursion(t, nil); err != nil {
		return nil, err
	}

	r := &jsonschema.Reflector{DoNotReference: true, Anonymous: true, Mapper: providedSchema}
	s := r.ReflectFromType(t)
	s.Version = ""
	s.ID = ""
	s.Definitions = nil

	if err := strictSchema(s, ""); err != nil {
		return nil, err
	}

	return s, nil
}

// checkRecursion fails when a struct, or a named slice, array or map, repeats on the current path
// through t's JSON-visible fields, elements and pointers, which would recurse the reflector without
// end. A type used twice side by side passes.
func checkRecursion(t reflect.Type, path []reflect.Type) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	// The reflector reflects an alias in its type's place, as it's checked here.
	if t.Implements(reflect.TypeFor[schemaAliaser]()) {
		if slices.Contains(path, t) {
			return fmt.Errorf("%w: %s", ErrRecursiveType, t)
		}

		aliaser, _ := reflect.TypeAssert[schemaAliaser](reflect.New(t))
		alias := reflect.TypeOf(aliaser.JSONSchemaAlias())

		return checkRecursion(alias, append(path, t))
	}

	if t.Implements(reflect.TypeFor[schemaProvider]()) || t == reflect.TypeFor[time.Time]() ||
		t == reflect.TypeFor[url.URL]() {
		return nil
	}

	switch marshallingOf(t) {
	case marshalsJSON:
		return fmt.Errorf("%w: %s", ErrCustomMarshaler, t)
	case marshalsText:
		return nil
	case marshalsFields:
	}

	container := t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map

	if !container && t.Kind() != reflect.Struct {
		return nil
	}

	if slices.Contains(path, t) {
		return fmt.Errorf("%w: %s", ErrRecursiveType, t)
	}

	if !container {
		return checkFields(t, append(path, t))
	}

	// An unnamed container stays off the path, so the error names the type on the cycle that has a
	// name: node, not []node.
	if t.Name() != "" {
		path = append(path, t)
	}

	return checkRecursion(t.Elem(), path)
}

// checkFields checks each field of the struct t the reflector reads, or the type its property
// alias names in its place.
func checkFields(t reflect.Type, path []reflect.Type) error {
	var alias func(string) any

	if t.Implements(reflect.TypeFor[propertyAliaser]()) {
		aliaser, _ := reflect.TypeAssert[propertyAliaser](reflect.New(t))
		alias = aliaser.JSONSchemaProperty
	}

	for f := range t.Fields() {
		name, ok := fieldName(f)

		if !ok {
			continue
		}

		next := f.Type

		// As the reflector does, a property's alias is reflected in place of its field's type.
		if alias != nil && name != "" {
			if a := alias(name); a != nil {
				next = reflect.TypeOf(a)
			}
		}

		if err := checkRecursion(next, path); err != nil {
			return err
		}
	}

	return nil
}

// fieldName mirrors the reflector's reading of a field: false for a field it skips, "" for one
// whose fields it inlines (an embedded struct, or any field tagged inline, exported or not), and
// otherwise the property's name.
func fieldName(f reflect.StructField) (string, bool) {
	tags := strings.Split(f.Tag.Get("json"), ",")
	schemaName, _, _ := strings.Cut(f.Tag.Get("jsonschema"), ",")

	if tags[0] == "-" || schemaName == "-" {
		return "", false
	}

	embedded := f.Type.Kind() == reflect.Struct ||
		f.Type.Kind() == reflect.Pointer && f.Type.Elem().Kind() == reflect.Struct

	if f.Anonymous && tags[0] == "" && embedded || slices.Contains(tags[1:], "inline") {
		return "", true
	}

	if !f.Anonymous && !f.IsExported() {
		return "", false
	}

	if tags[0] != "" {
		return tags[0], true
	}

	return f.Name, true
}

// providedSchema returns a copy of the schema a type's JSONSchema method supplies, a string schema
// for a type written as text, or nil for any other type, which the reflector reads itself. A type's
// methods may return a schema they share, or a list in it, with other calls or with another field,
// and the reflector writes a field's tags into the schema it gets, as do the strict pass and the
// caller's runtime constraints, so each use gets its own copy.
func providedSchema(t reflect.Type) *jsonschema.Schema {
	if t.Implements(reflect.TypeFor[schemaProvider]()) {
		provider, _ := reflect.TypeAssert[schemaProvider](reflect.New(t))

		return cloneSchema(provider.JSONSchema())
	}

	if marshallingOf(t) != marshalsText {
		return nil
	}

	// encoding/json writes a TextMarshaler as a string, whatever its fields.
	s := &jsonschema.Schema{Type: typeString}

	// The reflector extends only the schemas it makes itself.
	if t.Implements(reflect.TypeFor[schemaExtender]()) {
		extender, _ := reflect.TypeAssert[schemaExtender](reflect.New(t))

		extender.JSONSchemaExtend(s)
	}

	return cloneSchema(s)
}

// cloneSchema returns a deep copy of s that shares no node, list or map the reflector, the strict
// pass or a runtime constraint changes. The boolean schemas are immutable and stay shared.
func cloneSchema(s *jsonschema.Schema) *jsonschema.Schema {
	if s == nil || reflect.DeepEqual(s, jsonschema.TrueSchema) || isFalse(s) {
		return s
	}

	c := *s
	c.Required = slices.Clone(s.Required)
	c.Enum = slices.Clone(s.Enum)
	c.Examples = slices.Clone(s.Examples)
	c.Extras = cloneExtras(s.Extras)
	c.Definitions = cloneMap(s.Definitions)
	c.DependentSchemas = cloneMap(s.DependentSchemas)
	c.PatternProperties = cloneMap(s.PatternProperties)

	for _, list := range []*[]*jsonschema.Schema{&c.AllOf, &c.AnyOf, &c.OneOf, &c.PrefixItems} {
		*list = cloneList(*list)
	}

	for _, sub := range []**jsonschema.Schema{
		&c.Not, &c.If, &c.Then, &c.Else, &c.Items, &c.Contains, &c.AdditionalProperties, &c.PropertyNames, &c.ContentSchema,
	} {
		*sub = cloneSchema(*sub)
	}

	if s.Properties != nil {
		c.Properties = jsonschema.NewProperties()

		for pair := s.Properties.Oldest(); pair != nil; pair = pair.Next() {
			c.Properties.Set(pair.Key, cloneSchema(pair.Value))
		}
	}

	return &c
}

// cloneExtras copies Extras and the slices in it, which the reflector appends a repeated
// jsonschema_extras tag to.
func cloneExtras(extras map[string]any) map[string]any {
	out := maps.Clone(extras)

	for k, v := range out {
		switch v := v.(type) {
		case []string:
			out[k] = slices.Clone(v)
		case []any:
			out[k] = slices.Clone(v)
		}
	}

	return out
}

func cloneList(list []*jsonschema.Schema) []*jsonschema.Schema {
	if list == nil {
		return nil
	}

	out := make([]*jsonschema.Schema, len(list))

	for i, s := range list {
		out[i] = cloneSchema(s)
	}

	return out
}

func cloneMap[M ~map[string]*jsonschema.Schema](m M) M {
	if m == nil {
		return nil
	}

	out := make(M, len(m))

	for k, s := range m {
		out[k] = cloneSchema(s)
	}

	return out
}

// marshalling is how encoding/json writes a type that supplies no schema of its own.
type marshalling int

const (
	// marshalsFields is written from its fields or kind, as the reflector reads it.
	marshalsFields marshalling = iota

	// marshalsText is written as the string its MarshalText returns.
	marshalsText

	// marshalsJSON writes its own JSON, whose shape nothing describes.
	marshalsJSON
)

// marshallingOf reports how encoding/json writes t, through a method on t or *t. MarshalJSON and
// MarshalJSONTo win over MarshalText, as they do in encoding/json. time.Time and net.IP keep the
// formats the reflector gives them.
func marshallingOf(t reflect.Type) marshalling {
	if t == reflect.TypeFor[time.Time]() || t == reflect.TypeFor[net.IP]() {
		return marshalsFields
	}

	implements := func(iface reflect.Type) bool {
		return t.Implements(iface) || reflect.PointerTo(t).Implements(iface)
	}

	switch {
	case implements(reflect.TypeFor[json.Marshaler]()), implements(reflect.TypeFor[json.MarshalerTo]()):
		return marshalsJSON
	case implements(reflect.TypeFor[encoding.TextMarshaler]()):
		return marshalsText
	default:
		return marshalsFields
	}
}
