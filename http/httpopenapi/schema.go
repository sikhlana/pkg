package httpopenapi

import (
	"encoding"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3gen"

	"go.saifmahmud.name/pkg/http/httpvalidation"
)

const (
	// componentPrefix starts a reference to one of the document's components.
	componentPrefix = "#/components/schemas/"

	// selfPrefix starts the internal name of a type that encodes itself. openapi3gen walks every named struct and may
	// reference it as a component, as when it's recursive, so it needs a name; collect inlines every reference to it,
	// so the name, which no component name can hold, never reaches the document.
	selfPrefix = "~self:"
)

// protoComponent stands for a component a Describer listed beside the type it described, whose Go type isn't known.
type protoComponent struct{}

// described is what the document's describers say about a type, with the schema the claiming one gave once asked.
type described struct {
	name      string
	describer Describer
	ok        bool

	asked  bool
	schema Schema
	err    error
}

// request is the description of an accepted type: its parameters, and its body schema, nil without a body.
type request struct {
	parameters []*openapi3.Parameter
	body       *openapi3.SchemaRef
}

// schemas builds a document's schemas through openapi3gen and collects the components they reference. Every route
// type goes through one shared generator, so each named type is generated once and becomes one component.
type schemas struct {
	gen        *openapi3gen.Generator
	describers []Describer
	components openapi3.Schemas
	names      map[string]reflect.Type
	selfNames  map[reflect.Type]string
	claimedBy  map[string]string
	canonical  map[reflect.Type]*openapi3.Schema
	described  map[reflect.Type]described

	// err is the first failure the type-name generator met, which can't return one.
	err error

	// route is the route being recorded, which a component name's first claim is kept against.
	route string
}

// newSchemas returns schemas describing the types describers claim through them.
func newSchemas(describers []Describer) *schemas {
	s := &schemas{
		describers: describers,
		components: openapi3.Schemas{
			problemComponent:    openapi3.NewSchemaRef("", problemSchema()),
			validationComponent: openapi3.NewSchemaRef("", validationSchema()),
		},
		names:     map[string]reflect.Type{},
		selfNames: map[reflect.Type]string{},
		claimedBy: map[string]string{},
		canonical: map[reflect.Type]*openapi3.Schema{},
		described: map[reflect.Type]described{},
	}

	s.gen = openapi3gen.NewGenerator(
		openapi3gen.UseAllExportedFields(),
		openapi3gen.CreateFieldNameGenerator(func(f reflect.StructField, _ string) string { return jsonName(f) }),
		openapi3gen.CreateTypeNameGenerator(s.typeName),
		openapi3gen.CreateComponentSchemas(openapi3gen.ExportComponentSchemasOptions{
			ExportComponentSchemas: true,
			ExportTopLevelSchema:   true,
			ExportGenerics:         true,
		}),
		openapi3gen.SchemaCustomizer(s.customize),
	)

	return s
}

// request describes an accepted type. A struct's path, query and header fields become parameters, its form fields are
// left out, and the rest are its body. A struct with any such field has its body inlined, since its component would
// otherwise lack those fields wherever else it's used; any other type, a proto message and a type a Describer claims
// included, is its body as a whole, by reference when it's named.
func (s *schemas) request(t reflect.Type) (request, error) {
	e := deref(t)

	if e.Kind() != reflect.Struct || isTime(e) || isProto(e) || s.describe(e).ok {
		body, err := s.generate(t)

		return request{body: body}, err
	}

	var (
		req     request
		body    bool
		exclude = map[string]bool{}
	)

	for _, b := range boundFields(e) {
		in, param := openAPIIn(b.in)

		switch {
		case param:
			p, err := s.parameter(b, in)
			if err != nil {
				return request{}, err
			}

			req.parameters = append(req.parameters, p)
			exclude[jsonName(b.field)] = true
		case b.in == httpvalidation.InForm:
			exclude[jsonName(b.field)] = true
		default:
			body = true
		}
	}

	if !body {
		return req, nil
	}

	var err error

	if len(exclude) == 0 {
		req.body, err = s.generate(t)
	} else {
		req.body, err = s.inline(e, exclude)
	}

	return req, err
}

// parameter describes the parameter b documents at in.
func (s *schemas) parameter(b boundField, in string) (*openapi3.Parameter, error) {
	ref, err := s.generate(b.field.Type)
	if err != nil {
		return nil, err
	}

	ref, required := s.applyField(ref, b.field, true)

	return &openapi3.Parameter{
		Name:        b.name,
		In:          in,
		Required:    in == openapi3.ParameterInPath || required,
		Description: b.field.Tag.Get("description"),
		Schema:      ref,
	}, nil
}

// inline returns the body schema of struct t inline: its component's schema without the properties exclude names,
// t's own binding fields and those of the untagged structs embedded in it. t itself goes through the shared generator,
// so a type it reaches, t included, is a component with every json field.
func (s *schemas) inline(t reflect.Type, exclude map[string]bool) (*openapi3.SchemaRef, error) {
	if _, err := s.run(t); err != nil {
		return nil, err
	}

	full := s.canonical[t]

	if full == nil {
		return nil, fmt.Errorf("%w: %s", ErrUndescribableType, t)
	}

	body := *full
	body.Properties = make(openapi3.Schemas, len(full.Properties))
	body.Required = slices.DeleteFunc(slices.Clone(full.Required), func(name string) bool { return exclude[name] })

	for name, prop := range full.Properties {
		if !exclude[name] {
			body.Properties[name] = prop
		}
	}

	if err := s.walk(&body, map[string]bool{}, map[*openapi3.Schema]bool{}); err != nil {
		return nil, err
	}

	return openapi3.NewSchemaRef("", &body), nil
}

// generate returns the schema of t, a reference to its component for a named struct, from the shared generator, and
// collects the components the result references.
func (s *schemas) generate(t reflect.Type) (*openapi3.SchemaRef, error) {
	ref, err := s.run(t)
	if err != nil {
		return nil, err
	}

	if err = s.collect(ref, map[string]bool{}, map[*openapi3.Schema]bool{}); err != nil {
		return nil, err
	}

	return ref, nil
}

// run runs the shared generator from t, failing with the type-name generator's failure, or ErrUndescribableType for a
// type with no schema, or one the generator would never finish, as endless finds.
func (s *schemas) run(t reflect.Type) (*openapi3.SchemaRef, error) {
	if e := endless(t, map[reflect.Type]bool{}); e != nil {
		return nil, fmt.Errorf("%w: %s contains itself without a struct in between", ErrUndescribableType, e)
	}

	ref, err := s.gen.GenerateSchemaRef(t)

	if s.err != nil {
		err, s.err = s.err, nil
	}

	if err != nil {
		return nil, err
	}

	if ref == nil {
		return nil, fmt.Errorf("%w: %s", ErrUndescribableType, t)
	}

	return ref, nil
}

// endless returns a type that contains itself through pointers, slices and maps alone, t or one it reaches, or nil when
// there's none. openapi3gen describes a cycle by referring back to the component of a struct on it, and without one
// recurses until the stack overflows. endless follows what openapi3gen follows, so not arrays, which openapi3gen leaves
// open. seen holds the structs already walked, so a cycle through one ends.
func endless(t reflect.Type, seen map[reflect.Type]bool) reflect.Type {
	var path []reflect.Type

	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Map {
		if slices.Contains(path, t) {
			return t
		}

		// Go can only write such a cycle through a named type, which the error then names.
		if t.Name() != "" {
			path = append(path, t)
		}

		t = t.Elem()
	}

	if t.Kind() != reflect.Struct || seen[t] {
		return nil
	}

	seen[t] = true

	for _, f := range allJSONFields(t) {
		if e := endless(f.field.Type, seen); e != nil {
			return e
		}
	}

	return nil
}

// checkNested fails with ErrNestedProtoWithoutJSON for a proto message route type t reaches below its top level whose
// type lacks MarshalJSON, for a response (decode false), or UnmarshalJSON, for a request (decode true): only a
// top-level message goes through the protojson codec, and encoding/json writes a nested one through its JSON methods.
// A top-level message, and a Go struct with JSON methods of its own, aren't walked into.
func (s *schemas) checkNested(t reflect.Type, decode bool) error {
	if isProto(deref(t)) {
		return nil
	}

	return s.nested(t, decode, map[reflect.Type]bool{})
}

// nested walks t for checkNested. seen holds the types already walked, so a recursive type ends.
func (s *schemas) nested(t reflect.Type, decode bool, seen map[reflect.Type]bool) error {
	t = deref(t)

	if seen[t] {
		return nil
	}

	seen[t] = true

	switch t.Kind() { //nolint:exhaustive // Only containers and structs reach further types.
	case reflect.Slice, reflect.Array, reflect.Map:
		return s.nested(t.Elem(), decode, seen)
	case reflect.Struct:
		hasJSON := implements[json.Marshaler](t)

		if decode {
			hasJSON = implements[json.Unmarshaler](t)
		}

		switch {
		case isProto(t) && !hasJSON:
			name := t.String()

			if d := s.describe(t); d.ok {
				name = d.name + " (" + name + ")"
			}

			return fmt.Errorf("%w: %s", ErrNestedProtoWithoutJSON, name)
		case isProto(t), hasJSON, isTime(t):
			return nil
		}

		for _, f := range jsonFields(t) {
			if err := s.nested(f.Type, decode, seen); err != nil {
				return err
			}
		}
	}

	return nil
}

// selfName returns the internal name of t, a type that encodes itself, the same for every call.
func (s *schemas) selfName(t reflect.Type) string {
	name, ok := s.selfNames[t]

	if !ok {
		name = selfPrefix + strconv.Itoa(len(s.selfNames))
		s.selfNames[t] = name
		s.names[name] = t
	}

	return name
}

// inlineSelf returns ref, or when it refers to a type that encodes itself, a copy of that type's schema, so a field can
// carry its own keywords beside it.
func (s *schemas) inlineSelf(ref *openapi3.SchemaRef) *openapi3.SchemaRef {
	name, ok := strings.CutPrefix(ref.Ref, componentPrefix+selfPrefix)

	if !ok {
		return ref
	}

	schema := s.canonical[s.names[selfPrefix+name]]

	if schema == nil {
		return ref
	}

	inline := *schema

	return openapi3.NewSchemaRef("", &inline)
}

// typeName names the component of struct t: the name a Describer gives it, or <package>.<Type>, as componentName
// writes it. An unnamed struct gets no name, which keeps it inline, and one that encodes itself an internal name that
// collect inlines. Two types under one name record ErrComponentClash.
func (s *schemas) typeName(t reflect.Type) string {
	if s.encodesItself(t) {
		return s.selfName(t)
	}

	if t.Name() == "" {
		return ""
	}

	name := componentName(t)

	if d := s.describe(t); d.ok {
		name = d.name
	}

	if err := s.claim(name, t); err != nil && s.err == nil {
		s.err = err
	}

	return name
}

// claim records name as t's component name, failing with ErrComponentClash when another type has it. A proto type
// may take a name a Describer listed beside another message, since that's the same message, and two proto types may
// share one, as a type wrapping a generated message to add JSON methods does, the first keeping it.
func (s *schemas) claim(name string, t reflect.Type) error {
	prev, ok := s.names[name]

	switch {
	case !ok, prev == reflect.TypeFor[protoComponent]() && isProto(t):
		s.names[name] = t
		s.claimedBy[name] = s.route
	case prev != t && (!isProto(prev) || !isProto(t)):
		return fmt.Errorf("%w: %q for %s, from %s, and %s, from %s",
			ErrComponentClash, name, prev, s.claimedBy[name], t, s.route)
	}

	return nil
}

// claimProto records name as a component a Describer listed, failing with ErrComponentClash when a type other than
// a proto message has it.
func (s *schemas) claimProto(name string) error {
	prev, ok := s.names[name]

	switch {
	case !ok:
		s.names[name] = reflect.TypeFor[protoComponent]()
		s.claimedBy[name] = s.route
	case prev != reflect.TypeFor[protoComponent]() && !isProto(prev):
		return fmt.Errorf("%w: %q for %s, from %s, and a described message, from %s",
			ErrComponentClash, name, prev, s.claimedBy[name], s.route)
	}

	return nil
}

// customize adapts each schema openapi3gen generates. It drops openapi3gen's nullable flag, which OpenAPI 3.1 doesn't
// have; describes a type that encodes itself by what encoding/json writes, an open schema for a json.Marshaler, whose
// shape reflection can't know, and a string for an encoding.TextMarshaler; replaces the schema of a type a Describer
// claims, proto message or not, with the Describer's; and applies a struct's field tags to its properties. A struct's schema is kept as the one its component
// lists.
func (s *schemas) customize(_ string, t reflect.Type, _ reflect.StructTag, schema *openapi3.Schema) error {
	schema.Nullable = false

	if s.encodesItself(t) {
		*schema = openapi3.Schema{}

		if !implements[json.Marshaler](t) {
			schema.Type = &openapi3.Types{openapi3.TypeString}
		}

		s.canonical[t] = schema

		return nil
	}

	if t.Kind() != reflect.Struct || isTime(t) {
		return nil
	}

	if isProto(t) || s.describe(t).ok {
		if err := s.replace(t, schema); err != nil {
			return err
		}
	} else {
		if err := s.applyFields(t, schema); err != nil {
			return err
		}
	}

	s.canonical[t] = schema

	return nil
}

// replace sets schema to the schema t's Describer gives, wholesale, and merges the components it references, failing
// with ErrNotPluggedIn for a proto message no Describer claims.
func (s *schemas) replace(t reflect.Type, schema *openapi3.Schema) error {
	d := s.describe(t)

	if !d.ok {
		return fmt.Errorf("%w: %s", ErrNotPluggedIn, t)
	}

	desc, err := s.describeSchema(t, d)
	if err != nil {
		return fmt.Errorf("describing %s: %w", t, err)
	}

	var body openapi3.Schema

	if err = json.Unmarshal(desc.Body, &body); err != nil {
		return fmt.Errorf("decoding the schema of %s: %w", t, err)
	}

	*schema = body

	for _, name := range slices.Sorted(maps.Keys(desc.Components)) {
		if err = s.claimProto(name); err != nil {
			return err
		}

		if _, ok := s.components[name]; ok {
			continue
		}

		var c openapi3.Schema

		if err = json.Unmarshal(desc.Components[name], &c); err != nil {
			return fmt.Errorf("decoding component %s of %s: %w", name, t, err)
		}

		s.components[name] = &openapi3.SchemaRef{Value: &c}
	}

	return nil
}

// encodesItself reports whether encoding/json writes t through its own MarshalJSON or MarshalText, with a value or a
// pointer receiver, rather than by its fields or kind. time.Time, proto messages and types a Describer claims are
// described as they are, so they don't count.
func (s *schemas) encodesItself(t reflect.Type) bool {
	if isTime(t) || isProto(t) || s.describe(t).ok {
		return false
	}

	return implements[json.Marshaler](t) || implements[encoding.TextMarshaler](t)
}

// implements reports whether t or a pointer to it implements I.
func implements[I any](t reflect.Type) bool {
	iface := reflect.TypeFor[I]()

	return t.Implements(iface) || reflect.PointerTo(t).Implements(iface)
}

// componentName returns named type t's component name, <package>.<Type>: the package's name, which reflect's String
// gives, followed by the major-version element its import path ends in, if any, as majorElement finds it, so
// example.com/sites.Site and example.com/sites/v2.Site are sites.Site and sites.v2.Site; then the type's name, a
// generic instance's type arguments joined to it as genericName writes them.
func componentName(t reflect.Type) string {
	pkg, _, _ := strings.Cut(t.String(), ".")

	if v := majorElement(t.PkgPath()); v != "" && v != pkg {
		pkg += "." + v
	}

	return pkg + "." + genericName(t.Name())
}

// genericName returns a Go type's name with a generic instance's type arguments joined to it by "_", each qualified as
// packageName qualifies it, and every character a component name can't hold written "_": Page[example.com/sites/v2.Site]
// is Page_sites.v2.Site. reflect gives a type argument's import path but not its package's name.
func genericName(name string) string {
	var b strings.Builder

	start := 0

	for i := 0; i <= len(name); i++ {
		if i < len(name) && !strings.ContainsRune("[],* ", rune(name[i])) {
			continue
		}

		run := name[start:i]

		// The linker writes a dot in an import path's last element as %2e, as in gopkg.in/yaml%2ev3.
		if unescaped, err := url.PathUnescape(run); err == nil {
			run = unescaped
		}

		// A type's name has no dots, so the last one ends its package's path, gopkg.in's .v3 included.
		if slash := strings.LastIndexByte(run, '/'); slash >= 0 {
			if dot := strings.LastIndexByte(run, '.'); dot > slash {
				run = packageName(run[:dot]) + run[dot:]
			}
		}

		b.WriteString(run)

		if i < len(name) {
			b.WriteByte('_')
		}

		start = i + 1
	}

	return strings.TrimRight(sanitize(b.String()), "_")
}

// packageName returns how a type argument's package at importPath is qualified: the name it conventionally has, its
// path's last element, followed by its major-version element, as majorElement finds it. example.com/sites/v2 is
// sites.v2 and gopkg.in/yaml.v3 is yaml.v3.
func packageName(importPath string) string {
	elems := strings.Split(importPath, "/")
	last := elems[len(elems)-1]

	if len(elems) > 1 && majorElement(importPath) == last {
		return elems[len(elems)-2] + "." + last
	}

	return last
}

// majorElement returns the major-version element importPath ends in: a last element vN with N at least 2, as Go
// modules write a major version, or gopkg.in's .vN suffix on the last element. It returns empty for any other path.
func majorElement(importPath string) string {
	last := importPath[strings.LastIndexByte(importPath, '/')+1:]

	if n, ok := strings.CutPrefix(last, "v"); ok && isDigits(n) && n != "0" && n != "1" {
		return last
	}

	if i := strings.LastIndex(last, ".v"); i > 0 && isDigits(last[i+2:]) {
		return last[i+1:]
	}

	return ""
}

// isDigits reports whether s is one or more ASCII digits.
func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// describeSchema returns t's schema from d's Describer, asking it once per type.
func (s *schemas) describeSchema(t reflect.Type, d described) (Schema, error) {
	if !d.asked {
		d.schema, d.err = d.describer.Describe(t)
		d.asked = true
		s.described[t] = d
	}

	return d.schema, d.err
}

// describe returns what the document's describers say about t, asking them once per struct type; they claim no other
// kind.
func (s *schemas) describe(t reflect.Type) described {
	if t.Kind() != reflect.Struct {
		return described{}
	}

	if d, ok := s.described[t]; ok {
		return d
	}

	var d described

	for _, describer := range s.describers {
		if name, ok := describer.Describes(t); ok {
			d = described{name: name, describer: describer, ok: true}

			break
		}
	}

	s.described[t] = d

	return d
}

// collect adds every component ref reaches to the document's components, each with the schema generated for its
// type, and clears the names openapi3gen gives the schemas that aren't components. seen holds the component names already walked and visited the schemas, so a cycle ends.
func (s *schemas) collect(ref *openapi3.SchemaRef, seen map[string]bool, visited map[*openapi3.Schema]bool) error {
	if ref == nil {
		return nil
	}

	if self := s.inlineSelf(ref); self != ref {
		ref.Ref, ref.Value = "", self.Value

		return nil
	}

	if !isComponent(ref) {
		ref.Ref = ""
	}

	if ref.Ref == "" {
		return s.walk(ref.Value, seen, visited)
	}

	name := strings.TrimPrefix(ref.Ref, componentPrefix)

	if seen[name] {
		return nil
	}

	seen[name] = true

	c, ok := s.components[name]

	if !ok {
		schema := s.canonical[s.names[name]]

		if schema == nil {
			return fmt.Errorf("%w: %s, referenced without a schema", ErrUndescribableType, name)
		}

		c = &openapi3.SchemaRef{Value: schema}
		s.components[name] = c
	}

	return s.walk(c.Value, seen, visited)
}

// walk collects the components schema's subschemas reach.
func (s *schemas) walk(schema *openapi3.Schema, seen map[string]bool, visited map[*openapi3.Schema]bool) error {
	if schema == nil || visited[schema] {
		return nil
	}

	visited[schema] = true

	for _, ref := range subschemas(schema) {
		if err := s.collect(ref, seen, visited); err != nil {
			return err
		}
	}

	return nil
}

// subschemas returns the schemas schema holds, nil ones included.
func subschemas(schema *openapi3.Schema) openapi3.SchemaRefs {
	return slices.Concat(
		slices.Collect(maps.Values(schema.Properties)),
		schema.AllOf, schema.AnyOf, schema.OneOf, schema.PrefixItems,
		openapi3.SchemaRefs{schema.Items, schema.AdditionalProperties.Schema, schema.Not, schema.PropertyNames},
	)
}

// isComponent reports whether ref refers to one of the document's components, rather than holding its schema. The
// schemas openapi3gen returns carry their Go type's name until collect clears it.
func isComponent(ref *openapi3.SchemaRef) bool {
	return strings.HasPrefix(ref.Ref, componentPrefix)
}

// applyFields applies the validate and description tags of struct t's fields to their properties in schema, and its
// pointer fields' null, as applyField describes. A property only hidden fields named, as two equally embedded tagged
// fields hide each other, is left out, and one whose winning field isn't the one openapi3gen generated it from last is
// generated again from the winner's type.
func (s *schemas) applyFields(t reflect.Type, schema *openapi3.Schema) error {
	all := allJSONFields(t)
	last := map[string]flatField{}

	for _, f := range all {
		last[f.key] = f
	}

	winners := dominant(all)
	won := map[string]bool{}

	for _, f := range winners {
		won[f.key] = true
	}

	for name := range schema.Properties {
		if !won[name] {
			delete(schema.Properties, name)
			schema.Required = slices.DeleteFunc(schema.Required, func(r string) bool { return r == name })
		}
	}

	for _, f := range winners {
		prop := schema.Properties[f.key]

		if prop == nil {
			continue
		}

		if !slices.Equal(last[f.key].index, f.index) {
			ref, err := s.gen.GenerateSchemaRef(f.field.Type)
			if err != nil {
				return err
			}

			prop = ref
		}

		ref, required := s.applyField(prop, f.field, false)
		schema.Properties[f.key] = ref

		if required && !slices.Contains(schema.Required, f.key) {
			schema.Required = append(schema.Required, f.key)
		}
	}

	return nil
}

// applyField applies f's validate tag to its schema ref, reporting whether it makes f required. On a string or number
// field whose zero value omitempty or omitzero lets skip every rule, the schema also admits the zero value: in
// its enum when it has one, otherwise as an anyOf of the zero value and the constrained schema. A body field also takes
// its description tag, outermost; a scalar field with the json string option is a string, keeping its format, with no
// validate keywords; and a nullable field also allows null, in its type and its enum, as encoding/json writes a nil
// pointer, slice or map. A reference to a component carries them beside it. A parameter keeps its plain type, and its
// description goes on the parameter.
func (s *schemas) applyField(ref *openapi3.SchemaRef, f reflect.StructField, param bool) (*openapi3.SchemaRef, bool) {
	ref = s.inlineSelf(ref)
	rules := parseValidate(f.Tag.Get("validate"))

	if isComponent(ref) {
		if param {
			return ref, rules.requiredFor(f.Type)
		}

		return describedComponent(ref, f), rules.requiredFor(f.Type)
	}

	k := kindOf(f.Type)

	switch {
	case !param && quoted(f):
		quote(ref.Value)
	case applyRules(ref.Value, f.Type, rules) && rules.omitted && f.Type.Kind() != reflect.Pointer &&
		(k == kindString || k == kindNumber):
		ref = admitZero(ref, k)
	}

	if param {
		return ref, rules.requiredFor(f.Type)
	}

	if desc := f.Tag.Get("description"); desc != "" {
		ref.Value.Description = desc
	}

	if nullable(f) && ref.Value.Type != nil && !ref.Value.Type.Includes("null") {
		types := append(slices.Clone(*ref.Value.Type), "null")
		ref.Value.Type = &types

		if len(ref.Value.Enum) > 0 {
			ref.Value.Enum = append(ref.Value.Enum, nil)
		}
	}

	return ref, rules.requiredFor(f.Type)
}

// describedComponent returns a body field's reference to a component, with the field's description and, when it's
// nullable, null beside it.
func describedComponent(ref *openapi3.SchemaRef, f reflect.StructField) *openapi3.SchemaRef {
	desc := f.Tag.Get("description")

	switch {
	case nullable(f):
		return &openapi3.SchemaRef{Value: &openapi3.Schema{
			Description: desc,
			AnyOf: openapi3.SchemaRefs{
				ref,
				openapi3.NewSchemaRef("", &openapi3.Schema{Type: &openapi3.Types{"null"}}),
			},
		}}
	case desc != "":
		return &openapi3.SchemaRef{Value: &openapi3.Schema{Description: desc, AllOf: openapi3.SchemaRefs{ref}}}
	default:
		return ref
	}
}

// admitZero returns ref's constrained schema also admitting the zero value of kind k, a string or a number: added to
// its enum when it has one, otherwise as an anyOf of the zero value and ref.
func admitZero(ref *openapi3.SchemaRef, k kind) *openapi3.SchemaRef {
	var zero any = ""

	if k == kindNumber {
		zero = float64(0)
	}

	if len(ref.Value.Enum) > 0 {
		if !slices.Contains(ref.Value.Enum, zero) {
			ref.Value.Enum = append(ref.Value.Enum, zero)
		}

		return ref
	}

	return openapi3.NewSchemaRef("", &openapi3.Schema{
		AnyOf: openapi3.SchemaRefs{openapi3.NewSchemaRef("", &openapi3.Schema{Const: zero}), ref},
	})
}

// quoted reports whether f is a number or a boolean with the json string option, which encoding/json reads and
// writes as a quoted string.
func quoted(f reflect.StructField) bool {
	_, opts, _ := strings.Cut(f.Tag.Get("json"), ",")

	if !slices.Contains(strings.Split(opts, ","), "string") {
		return false
	}

	return kindOf(f.Type) == kindNumber || deref(f.Type).Kind() == reflect.Bool
}

// quote turns schema, a number's or a boolean's, into the string encoding/json writes for it with the json string
// option, keeping its format and dropping its numeric bounds.
func quote(schema *openapi3.Schema) {
	schema.Type = &openapi3.Types{openapi3.TypeString}
	schema.Min, schema.Max = nil, nil
	schema.ExclusiveMin, schema.ExclusiveMax = openapi3.ExclusiveBound{}, openapi3.ExclusiveBound{}
	schema.MultipleOf = nil
	schema.Enum = nil
}

// jsonName returns the name encoding/json gives f: its json tag's name, or its Go name.
func jsonName(f reflect.StructField) string {
	if name := tagName(f, "json"); name != "" {
		return name
	}

	return f.Name
}

// nullable reports whether encoding/json may write f as null: a pointer, slice or map field, []byte included, whose
// json tag has neither omitempty nor omitzero.
func nullable(f reflect.StructField) bool {
	switch f.Type.Kind() { //nolint:exhaustive // Only these kinds encode their nil value as null.
	case reflect.Pointer, reflect.Slice, reflect.Map:
		return !omits(f)
	default:
		return false
	}
}

// omits reports whether f's json tag has omitempty or omitzero.
func omits(f reflect.StructField) bool {
	_, opts, _ := strings.Cut(f.Tag.Get("json"), ",")

	for opt := range strings.SplitSeq(opts, ",") {
		if opt == "omitempty" || opt == "omitzero" {
			return true
		}
	}

	return false
}

// isProto reports whether struct t is a proto message: its pointer has a ProtoReflect method.
func isProto(t reflect.Type) bool {
	if t.Kind() != reflect.Struct {
		return false
	}

	m, ok := reflect.PointerTo(t).MethodByName("ProtoReflect")

	return ok && m.Type.NumIn() == 1 && m.Type.NumOut() == 1
}

// isTime reports whether t is time.Time, which openapi3gen describes as a date-time string.
func isTime(t reflect.Type) bool {
	return t == reflect.TypeFor[time.Time]()
}

// sanitize replaces each character a component name can't hold with "_", as in a generic type's name.
func sanitize(name string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		default:
			return '_'
		}
	}, name)
}
