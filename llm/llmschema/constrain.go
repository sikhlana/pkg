package llmschema

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"

	"github.com/invopop/jsonschema"
)

// SetEnum constrains the property at path to values. A path is a list of property names, and
// walking it passes through an array's items and a nullable property's non-null branch. On an
// array the values constrain its elements; on a nullable property they constrain the non-null
// branch, so null stays allowed. An empty values list changes nothing, since strict mode reads an
// empty enum as "nothing is valid".
//
// It fails with [ErrUnknownPath], leaving s unchanged, when path names no property, ends inside a
// property built by [Object], or ends on the schema true or false, and with [ErrNotString] when the
// values it would constrain aren't strings.
func SetEnum(s *jsonschema.Schema, values []string, path ...string) error {
	target, err := resolve(s, path)
	if err != nil {
		return err
	}

	target = descend(target)

	if isFragment(target) || isBoolean(target) {
		return unknownPath(path)
	}

	if len(values) == 0 {
		return nil
	}

	if target.Type != typeString {
		return fmt.Errorf("%w: %q", ErrNotString, path)
	}

	target.Enum = make([]any, len(values))

	for i, v := range values {
		target.Enum[i] = v
	}

	return nil
}

// Describe replaces the description of the property at path, walked as [SetEnum] walks it. On a
// nullable property the description goes on the non-null branch, beside its limits.
//
// It fails with [ErrUnknownPath], leaving s unchanged, when path names no property, ends inside a
// property built by [Object], or ends on the schema true or false.
func Describe(s *jsonschema.Schema, description string, path ...string) error {
	target, err := resolve(s, path)
	if err != nil {
		return err
	}

	if branch := nonNull(target); branch != nil {
		target = branch
	}

	if isFragment(target) || isBoolean(target) {
		return unknownPath(path)
	}

	target.Description = description

	return nil
}

// SetProperty adds a strict copy of value to the object s as the property name, replacing any
// property of that name, and lists it as required, so the schema stays strict. value itself is
// left unchanged. It fails as the strict pass does, with [ErrOpenObject] or
// [ErrUnsupportedKeyword], when value can't be made strict, and with ErrUnsupportedKeyword on the
// schema true or false, leaving s unchanged too.
func SetProperty(s *jsonschema.Schema, name string, value *jsonschema.Schema) error {
	// A boolean schema is a shared package value, and as a required property true is open and false
	// leaves no valid answer.
	if isBoolean(value) {
		return fmt.Errorf("%w: %q", ErrUnsupportedKeyword, pointer("", kwProperties, name))
	}

	value = cloneSchema(value)

	if err := strictSchema(value, pointer("", kwProperties, name)); err != nil {
		return err
	}

	if s.Properties == nil {
		s.Properties = jsonschema.NewProperties()
	}

	s.Properties.Set(name, value)

	if !slices.Contains(s.Required, name) {
		s.Required = append(s.Required, name)
	}

	s.AdditionalProperties = jsonschema.FalseSchema

	return nil
}

// Object returns a closed object schema whose properties, in sorted name order and all required,
// are the fragments made strict by [StrictFragment]. Each property keeps its fragment as raw JSON,
// so keywords invopop doesn't model and the fragment's own property order survive [Wire] and
// [Validate]; [SetEnum] and [Describe] can't reach inside one. It fails as StrictFragment does,
// naming the fragment, and with [ErrUnsupportedKeyword], naming the pointer, on a false fragment,
// which leaves no valid answer, or on one holding $ref, $dynamicRef, $defs or definitions: nested
// under its property, a local reference no longer resolves, and an external one would be loaded
// from elsewhere.
func Object(fragments map[string]jsontext.Value) (*jsonschema.Schema, error) {
	names := slices.Sorted(maps.Keys(fragments))
	properties := jsonschema.NewProperties()

	for _, name := range names {
		if err := refuseReferences(fragments[name], pointer("", kwProperties, name)); err != nil {
			return nil, err
		}

		strict, err := StrictFragment(fragments[name])
		if err != nil {
			return nil, fmt.Errorf("making fragment %q strict: %w", name, err)
		}

		// A strict fragment is an object or false, and false leaves no valid answer.
		if strict.Kind() != '{' {
			return nil, fmt.Errorf("%w: %q", ErrUnsupportedKeyword, pointer("", kwProperties, name))
		}

		members, err := readObject(strict)
		if err != nil {
			return nil, fmt.Errorf("reading fragment %q: %w", name, err)
		}

		extras := make(map[string]any, len(members))

		for _, m := range members {
			extras[m.name] = m.value
		}

		properties.Set(name, &jsonschema.Schema{Extras: extras})
	}

	return &jsonschema.Schema{
		Type:                 typeObject,
		Properties:           properties,
		Required:             names,
		AdditionalProperties: jsonschema.FalseSchema,
	}, nil
}

// resolve walks path from s, through arrays' items and nullable wrappers' non-null branches, to
// the property it names.
func resolve(s *jsonschema.Schema, path []string) (*jsonschema.Schema, error) {
	node := s

	for _, name := range path {
		node = descend(node)

		if isFragment(node) || node.Properties == nil {
			return nil, unknownPath(path)
		}

		next, ok := node.Properties.Get(name)

		if !ok {
			return nil, unknownPath(path)
		}

		node = next
	}

	return node, nil
}

// descend passes through nullable wrappers to their non-null branch and through arrays to their
// items, as often as they nest.
func descend(s *jsonschema.Schema) *jsonschema.Schema {
	for {
		switch branch := nonNull(s); {
		case branch != nil:
			s = branch
		case s.Type == typeArray && s.Items != nil:
			s = s.Items
		default:
			return s
		}
	}
}

// nonNull returns the other branch of a two-branch anyOf or oneOf whose one branch is null, or nil
// when s isn't such a wrapper.
func nonNull(s *jsonschema.Schema) *jsonschema.Schema {
	for _, branches := range [][]*jsonschema.Schema{s.AnyOf, s.OneOf} {
		if len(branches) != 2 {
			continue
		}

		if branches[1].Type == typeNull {
			return branches[0]
		}

		if branches[0].Type == typeNull {
			return branches[1]
		}
	}

	return nil
}

func unknownPath(path []string) error {
	return fmt.Errorf("%w: %q", ErrUnknownPath, path)
}

// refuseReferences fails on a reference or definitions keyword anywhere in a fragment's JSON. It
// walks every token rather than known subschema keywords, so no keyword that holds a schema is
// missed; a property named like one is refused too.
func refuseReferences(v jsontext.Value, ptr string) error {
	d := jsontext.NewDecoder(bytes.NewReader(v))

	for {
		tok, err := d.ReadToken()

		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("reading %q: %w", ptr, err)
		}

		// A string read as an odd-numbered token of an object is a member name.
		kind, n := d.StackIndex(d.StackDepth())

		if tok.Kind() != '"' || kind != '{' || n%2 == 0 {
			continue
		}

		switch tok.String() {
		case kwRef, kwDynamicRef, kwDefs, kwDefinitions:
			return fmt.Errorf("%w: %q", ErrUnsupportedKeyword, ptr+string(d.StackPointer()))
		}
	}
}

// isBoolean reports the schema true or false, which invopop shares as package values.
func isBoolean(s *jsonschema.Schema) bool {
	return isFalse(s) || reflect.DeepEqual(s, jsonschema.TrueSchema)
}
