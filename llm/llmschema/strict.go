package llmschema

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/invopop/jsonschema"
)

const (
	typeObject = "object"
	typeArray  = "array"
	typeNull   = "null"
	typeString = "string"
)

const (
	kwType                 = "type"
	kwProperties           = "properties"
	kwRequired             = "required"
	kwAdditionalProperties = "additionalProperties"
	kwPatternProperties    = "patternProperties"
	kwItems                = "items"
	kwPrefixItems          = "prefixItems"
	kwAnyOf                = "anyOf"
	kwOneOf                = "oneOf"
	kwAllOf                = "allOf"
	kwDefs                 = "$defs"
	kwDefinitions          = "definitions"
	kwDescription          = "description"
	kwFormat               = "format"
	kwNot                  = "not"
	kwRef                  = "$ref"
	kwDynamicRef           = "$dynamicRef"
	kwContains             = "contains"
	kwPropertyNames        = "propertyNames"
	kwMinLength            = "minLength"
	kwMaxLength            = "maxLength"
	kwDefault              = "default"
	kwPattern              = "pattern"
	kwMinimum              = "minimum"
	kwMaximum              = "maximum"
	kwExclusiveMinimum     = "exclusiveMinimum"
	kwExclusiveMaximum     = "exclusiveMaximum"
	kwMultipleOf           = "multipleOf"
	kwMinItems             = "minItems"
	kwMaxItems             = "maxItems"
	kwUniqueItems          = "uniqueItems"
	kwMinProperties        = "minProperties"
	kwMaxProperties        = "maxProperties"
)

// StrictFragment returns a strict copy of a JSON schema fragment published elsewhere, given and
// returned as a [jsontext.Value]: every object closed, every property required, and a property the
// fragment left optional made nullable, as anyOf with null and its description and limits on the
// non-null branch. Members keep their declared order and nothing is removed, so the copy is the
// full schema to cut a wire form from with [Wire] and to validate answers against with [Validate].
// The fragment itself is left unmodified.
//
// It fails with [ErrOpenObject], naming the JSON Pointer, on a node strict mode can't close without
// changing its meaning, with [ErrUnsupportedKeyword], naming the keyword, on any keyword outside
// llmschema's allowlist (the README lists it; x- extensions are kept) or a $ref, anyOf or oneOf
// beside properties, and with [ErrOneOfWithAnyOf] on a node holding both. oneOf becomes anyOf, as
// both wire forms read it, so [Validate] enforces what the model was told. The fragment's own $defs
// and the local $refs into them are kept, and resolve from its root.
func StrictFragment(fragment jsontext.Value) (jsontext.Value, error) {
	out, err := strictValue(fragment, "")
	if err != nil {
		return nil, err
	}

	// A boolean fragment comes back as the caller's own bytes, which Compact would rewrite in place.
	out = out.Clone()

	if err = out.Compact(); err != nil {
		return nil, fmt.Errorf("compacting fragment: %w", err)
	}

	return out, nil
}

func openObject(ptr string) error {
	return fmt.Errorf("%w: %q", ErrOpenObject, ptr)
}

// unsupported reports a keyword llmschema refuses at its JSON Pointer: one outside the allowlist,
// or one the allowlist admits that the strict pass can't keep satisfiable where it stands.
func unsupported(ptr, keyword string) error {
	return fmt.Errorf("%w: %q", ErrUnsupportedKeyword, pointer(ptr, keyword))
}

func oneOfWithAnyOf(ptr string) error {
	return fmt.Errorf("%w: %q", ErrOneOfWithAnyOf, ptr)
}

// branches returns the elements of an array keyword, or nil when it's absent or not an array.
func branches(members []member, keyword string) []jsontext.Value {
	list, _ := lookup(members, keyword)

	values, err := readArray(list)
	if err != nil {
		return nil
	}

	return values
}

// strictSchema makes s strict in place under the rule StrictFragment applies to JSON.
func strictSchema(s *jsonschema.Schema, ptr string) error {
	switch {
	case isFragment(s), isFalse(s):
		return nil
	case acceptsAnything(s), len(s.PatternProperties) > 0,
		s.AdditionalProperties != nil && !isFalse(s.AdditionalProperties),
		s.Type == typeObject && s.Properties == nil && s.AdditionalProperties == nil,
		s.Type == typeArray && s.Items == nil:
		return openObject(ptr)
	}

	if err := allowedSchema(s, ptr); err != nil {
		return err
	}

	switch {
	case s.Ref != "":
		return unsupported(ptr, kwRef)
	case ptr != "" && s.Definitions != nil:
		return unsupported(ptr, kwDefs)
	case s.Properties != nil && s.AnyOf != nil:
		return unsupported(ptr, kwAnyOf)
	case s.Properties != nil && s.OneOf != nil:
		return unsupported(ptr, kwOneOf)
	case s.AnyOf != nil && s.OneOf != nil:
		return oneOfWithAnyOf(ptr)
	}

	if s.Properties != nil {
		if err := strictProperties(s, ptr); err != nil {
			return err
		}
	} else if s.Type == typeObject {
		s.Required = nil
	}

	if err := strictSubschemas(s, ptr); err != nil {
		return err
	}

	// Validation then means what the wire form says: both providers read oneOf as anyOf.
	if s.OneOf != nil {
		s.AnyOf, s.OneOf = s.OneOf, nil
	}

	return nil
}

func strictProperties(s *jsonschema.Schema, ptr string) error {
	var names []string

	for pair := s.Properties.Oldest(); pair != nil; pair = pair.Next() {
		if err := strictSchema(pair.Value, pointer(ptr, kwProperties, pair.Key)); err != nil {
			return err
		}

		if !slices.Contains(s.Required, pair.Key) && !nullableSchema(pair.Value) {
			pair.Value = &jsonschema.Schema{AnyOf: []*jsonschema.Schema{pair.Value, {Type: typeNull}}}
		}

		names = append(names, pair.Key)
	}

	s.Required = names
	s.AdditionalProperties = jsonschema.FalseSchema

	return nil
}

func strictSubschemas(s *jsonschema.Schema, ptr string) error {
	if s.Items != nil {
		if err := strictSchema(s.Items, pointer(ptr, kwItems)); err != nil {
			return err
		}
	}

	for _, list := range []struct {
		keyword string
		schemas []*jsonschema.Schema
	}{{kwPrefixItems, s.PrefixItems}, {kwAnyOf, s.AnyOf}, {kwOneOf, s.OneOf}} {
		for i, sub := range list.schemas {
			if err := strictSchema(sub, pointer(ptr, list.keyword, strconv.Itoa(i))); err != nil {
				return err
			}
		}
	}

	for _, name := range slices.Sorted(maps.Keys(s.Definitions)) {
		if err := strictSchema(s.Definitions[name], pointer(ptr, kwDefs, name)); err != nil {
			return err
		}
	}

	return nil
}

// isFragment reports a node built by [Object] from a strict fragment, whose keywords are held as
// raw JSON in Extras. It's already strict, and the strict pass and the path walk don't descend.
func isFragment(s *jsonschema.Schema) bool {
	modelled := *s
	modelled.Extras = nil

	// Object builds a node from Extras alone; a schema a type supplies may carry raw extras beside
	// its modelled keywords, and is strict-checked like any other.
	if len(s.Extras) == 0 || !reflect.DeepEqual(modelled, jsonschema.Schema{}) {
		return false
	}

	for _, v := range s.Extras {
		if _, ok := v.(jsontext.Value); !ok {
			return false
		}
	}

	return true
}

func isFalse(s *jsonschema.Schema) bool {
	return reflect.DeepEqual(s, jsonschema.FalseSchema)
}

// acceptsAnything reports a schema with no keyword that constrains the value, true included.
func acceptsAnything(s *jsonschema.Schema) bool {
	return s.Type == "" && s.Ref == "" && s.DynamicRef == "" && s.Enum == nil && s.Const == nil &&
		s.AnyOf == nil && s.OneOf == nil && s.AllOf == nil && s.Not == nil &&
		s.Properties == nil && s.Items == nil && s.PrefixItems == nil
}

// nullableSchema is [nullableValue] for the reflector's schema type.
func nullableSchema(s *jsonschema.Schema) bool {
	raw, err := json.Marshal(s)

	return err == nil && nullableValue(raw)
}

// strictValue is the strict pass over a JSON schema node, returning its strict copy.
func strictValue(v jsontext.Value, ptr string) (jsontext.Value, error) {
	if v.Kind() == 'f' {
		return v, nil
	}

	if v.Kind() != '{' {
		return nil, openObject(ptr)
	}

	members, err := readObject(v)
	if err != nil {
		return nil, fmt.Errorf("reading %q: %w", ptr, err)
	}

	if err = refuseNode(members, ptr); err != nil {
		return nil, err
	}

	if has(members, kwProperties) {
		if members, err = strictMembers(members, ptr); err != nil {
			return nil, err
		}
	} else if slices.Contains(typesOf(members), typeObject) {
		// A closed object with no properties can't have a required member.
		members = slices.DeleteFunc(members, func(m member) bool { return m.name == kwRequired })
	}

	for i, m := range members {
		sub := pointer(ptr, m.name)

		switch m.name {
		case kwItems:
			members[i].value, err = strictValue(m.value, sub)
		case kwPrefixItems, kwAnyOf, kwOneOf:
			members[i].value, err = strictList(m.value, sub)
		case kwDefs, kwDefinitions:
			members[i].value, err = strictMap(m.value, sub, nil)
		}

		if err != nil {
			return nil, err
		}

		// Validation then means what the wire form says: both providers read oneOf as anyOf.
		if m.name == kwOneOf {
			members[i].name = kwAnyOf
		}
	}

	return writeObject(members), nil
}

// refuseNode fails on a JSON schema node the strict pass can't make strict.
func refuseNode(members []member, ptr string) error {
	additional, at := lookup(members, kwAdditionalProperties)
	types := typesOf(members)

	// A referenced definition is checked on its own, so a node pointing at one isn't open for lacking
	// properties or items itself.
	referenced := has(members, kwRef) || has(members, kwDynamicRef)

	switch {
	case !constrains(members), has(members, kwPatternProperties), at >= 0 && additional.Kind() != 'f',
		!referenced && slices.Contains(types, typeObject) && !has(members, kwProperties) && at < 0,
		!referenced && slices.Contains(types, typeArray) && !has(members, kwItems):
		return openObject(ptr)
	}

	for _, m := range members {
		if classify(m.name) == classOther {
			return unsupported(ptr, m.name)
		}
	}

	if keyword := draftForm(members); keyword != "" {
		return unsupported(ptr, keyword)
	}

	switch {
	case has(members, kwRef) && has(members, kwProperties):
		return unsupported(ptr, kwRef)
	case has(members, kwProperties) && has(members, kwAnyOf):
		return unsupported(ptr, kwAnyOf)
	case has(members, kwProperties) && has(members, kwOneOf):
		return unsupported(ptr, kwOneOf)
	case has(members, kwAnyOf) && has(members, kwOneOf):
		return oneOfWithAnyOf(ptr)
	default:
		return nil
	}
}

// strictMembers closes an object schema with properties, requires every property and makes the
// ones it didn't require nullable.
func strictMembers(members []member, ptr string) ([]member, error) {
	required, _ := lookup(members, kwRequired)

	listed, err := stringList(required)
	if err != nil {
		return nil, fmt.Errorf("reading %q: %w", pointer(ptr, kwRequired), err)
	}

	properties, at := lookup(members, kwProperties)

	var names []jsontext.Value

	members[at].value, err = strictMap(
		properties,
		pointer(ptr, kwProperties),
		func(name string, v jsontext.Value) jsontext.Value {
			names = append(names, stringValue(name))

			if slices.Contains(listed, name) || nullableValue(v) {
				return v
			}

			return nullable(v)
		},
	)
	if err != nil {
		return nil, err
	}

	if len(names) > 0 {
		members = put(members, kwRequired, writeArray(names))
	} else {
		members = slices.DeleteFunc(members, func(m member) bool { return m.name == kwRequired })
	}

	return put(members, kwAdditionalProperties, jsontext.Value("false")), nil
}

func nullable(v jsontext.Value) jsontext.Value {
	null := writeObject([]member{{name: kwType, value: stringValue(typeNull)}})

	return writeObject([]member{{name: kwAnyOf, value: writeArray([]jsontext.Value{v, null})}})
}

// strictMap makes each member of an object of schemas strict, then passes it through then when set.
func strictMap(v jsontext.Value, ptr string, then func(string, jsontext.Value) jsontext.Value) (jsontext.Value, error) {
	members, err := readObject(v)
	if err != nil {
		return nil, fmt.Errorf("reading %q: %w", ptr, err)
	}

	for i, m := range members {
		if members[i].value, err = strictValue(m.value, pointer(ptr, m.name)); err != nil {
			return nil, err
		}

		if then != nil {
			members[i].value = then(m.name, members[i].value)
		}
	}

	return writeObject(members), nil
}

func strictList(v jsontext.Value, ptr string) (jsontext.Value, error) {
	values, err := readArray(v)
	if err != nil {
		return nil, fmt.Errorf("reading %q: %w", ptr, err)
	}

	for i, sub := range values {
		if values[i], err = strictValue(sub, pointer(ptr, strconv.Itoa(i))); err != nil {
			return nil, err
		}
	}

	return writeArray(values), nil
}

func has(members []member, name string) bool {
	_, at := lookup(members, name)

	return at >= 0
}

// constrains reports whether a schema object has a keyword that constrains the value.
func constrains(members []member) bool {
	return slices.ContainsFunc(members, func(m member) bool {
		switch m.name {
		case kwType, kwRef, kwDynamicRef, "enum", "const", kwAnyOf, kwOneOf, kwAllOf, kwNot,
			kwProperties, kwItems, kwPrefixItems:
			return true
		default:
			return false
		}
	})
}

// typesOf returns a schema object's type keyword as a list, whether it's one name or several.
func typesOf(members []member) []string {
	v, at := lookup(members, kwType)

	if at < 0 {
		return nil
	}

	if v.Kind() == '"' {
		return []string{unquote(v)}
	}

	list, _ := stringList(v)

	return list
}

func stringList(v jsontext.Value) ([]string, error) {
	if v == nil {
		return nil, nil
	}

	values, err := readArray(v)
	if err != nil {
		return nil, err
	}

	out := make([]string, len(values))

	for i, value := range values {
		out[i] = unquote(value)
	}

	return out, nil
}

// nullableValue reports whether a schema object accepts null: its type or an anyOf or oneOf branch
// names it, and no keyword beside that refuses it.
func nullableValue(v jsontext.Value) bool {
	members, err := readObject(v)
	if err != nil {
		return false
	}

	named := slices.Contains(typesOf(members), typeNull) ||
		slices.ContainsFunc(branches(members, kwAnyOf), isNullSchema) ||
		slices.ContainsFunc(branches(members, kwOneOf), isNullSchema)

	return named && !refusesNull(v)
}

// refusesNull reports whether a schema fails null: its type, enum or const leaves null out, or every
// branch refuses it. A $ref isn't followed, so it never counts as refusing.
func refusesNull(v jsontext.Value) bool {
	if v.Kind() == 'f' {
		return true
	}

	members, err := readObject(v)
	if err != nil {
		return false
	}

	if has(members, kwType) && !slices.Contains(typesOf(members), typeNull) {
		return true
	}

	if constant, at := lookup(members, "const"); at >= 0 && constant.Kind() != 'n' {
		return true
	}

	isNull := func(v jsontext.Value) bool { return v.Kind() == 'n' }

	if has(members, "enum") && !slices.ContainsFunc(branches(members, "enum"), isNull) {
		return true
	}

	accepts := func(v jsontext.Value) bool { return !refusesNull(v) }

	return has(members, kwAnyOf) && !slices.ContainsFunc(branches(members, kwAnyOf), accepts) ||
		has(members, kwOneOf) && !slices.ContainsFunc(branches(members, kwOneOf), accepts)
}

func isNullSchema(v jsontext.Value) bool {
	members, err := readObject(v)

	return err == nil && slices.Equal(typesOf(members), []string{typeNull})
}

// draftForm returns a keyword written in a form older drafts used, which [Validate]'s draft
// 2020-12 compiler refuses: an array of item schemas, or a boolean exclusive bound. It returns ""
// when there's none.
func draftForm(members []member) string {
	if items, _ := lookup(members, kwItems); items.Kind() == '[' {
		return kwItems
	}

	for _, keyword := range []string{kwExclusiveMinimum, kwExclusiveMaximum} {
		if bound, _ := lookup(members, keyword); bound.Kind() == 't' || bound.Kind() == 'f' {
			return keyword
		}
	}

	return ""
}

// keywordClass is what llmschema does with a schema keyword. Anything outside the allowlist, the
// classes other than classOther, is refused by name at its pointer, at build time and in [Wire],
// so a keyword nobody listed can't slip through.
type keywordClass int

const (
	// classOther is outside the allowlist: refused.
	classOther keywordClass = iota

	// classStructure shapes the answer: kept everywhere.
	classStructure

	// classAnnotation is an annotation both wire forms keep.
	classAnnotation

	// classDropped is an annotation Wire drops without a word in the description.
	classDropped

	// classLimit bounds a value, and goes to the wire or into the description as the policy says.
	classLimit

	// classVendor is an x- extension: kept in the full schema, dropped silently by Wire.
	classVendor
)

func classify(name string) keywordClass {
	switch name {
	case kwType, kwProperties, kwRequired, kwAdditionalProperties, kwItems, kwPrefixItems, "enum", "const",
		kwAnyOf, kwOneOf, kwDefs, kwDefinitions, kwRef:
		return classStructure
	case kwDescription, "title", kwDefault:
		return classAnnotation
	case "examples", "$comment", "deprecated", "readOnly", "writeOnly", "$schema", "$id":
		return classDropped
	case kwMinLength, kwMaxLength, kwPattern, kwMinimum, kwMaximum, kwExclusiveMinimum, kwExclusiveMaximum,
		kwMultipleOf, kwMinItems, kwMaxItems, kwUniqueItems, kwMinProperties, kwMaxProperties, kwFormat:
		return classLimit
	}

	if strings.HasPrefix(name, "x-") {
		return classVendor
	}

	return classOther
}

// allowedSchema refuses the first keyword of s outside the allowlist. The node is marshalled to
// list its keywords as they'd reach the wire, Extras included.
func allowedSchema(s *jsonschema.Schema, ptr string) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("marshalling %q: %w", ptr, err)
	}

	members, err := readObject(raw)
	if err != nil {
		return fmt.Errorf("reading %q: %w", ptr, err)
	}

	for _, m := range members {
		if classify(m.name) == classOther {
			return unsupported(ptr, m.name)
		}
	}

	return nil
}
