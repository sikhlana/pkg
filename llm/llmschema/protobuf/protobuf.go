// Package protobuf builds [llmschema] schemas from proto messages through [protoschema], under
// the rules llmschema applies to Go types. It's a package of its own so a caller using only Go types
// doesn't compile protobuf.
package protobuf

import (
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"

	"github.com/invopop/jsonschema"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"go.saifmahmud.name/pkg/llm/llmschema"
	"go.saifmahmud.name/pkg/proto/protoschema"
)

// FromProto returns the [jsonschema.Schema] of a proto message in the shape
// [google.golang.org/protobuf/encoding/protojson] writes, built by [protoschema]: closed, fully
// inlined, carrying the message's protovalidate rules and offering no enum zero value. Every field
// is required, and a field with presence (an optional scalar, a message or a oneof member) is also
// nullable unless protovalidate marks it required or it's a proto2 required field (editions
// LEGACY_REQUIRED), which protojson refuses to leave unset. Each oneof member's description says to
// set at most one of its group, since the schema can't express that exclusivity; an answer setting
// two passes [llmschema.Validate] and fails
// [google.golang.org/protobuf/encoding/protojson.Unmarshal]. Given [protoregistry.Files] built from
// a descriptor set that kept its source info, each field's leading comment becomes its
// description; nil means none.
//
// It fails with [llmschema.ErrOpenObject] on a map field, on google.protobuf.Struct, Value,
// ListValue or Any, and on a message that holds itself.
func FromProto(desc protoreflect.MessageDescriptor, files *protoregistry.Files) (*jsonschema.Schema, error) {
	s := protoschema.New(protoschema.Options{Closed: true, OmitEnumZero: true, Comments: files}).Message(desc)
	presence(s, desc)

	// The same strict pass as a published fragment's makes the remaining fields nullable and refuses
	// open objects, so proto messages and Go types follow one rule.
	raw, err := json.Marshal(s, json.Deterministic(true))
	if err != nil {
		return nil, fmt.Errorf("marshalling schema: %w", err)
	}

	strict, err := llmschema.StrictFragment(raw)
	if err != nil {
		return nil, err
	}

	var out jsonschema.Schema

	if err = json.Unmarshal(strict, &out); err != nil {
		return nil, fmt.Errorf("unmarshalling schema: %w", err)
	}

	return &out, nil
}

// presence lists as required each field of the object s that must not be null, matched to md's
// fields by JSON name, describes oneof members as exclusive, and recurses into message fields.
func presence(s *jsonschema.Schema, md protoreflect.MessageDescriptor) {
	if s.Properties == nil {
		return
	}

	fields := md.Fields()

	var required []string

	for i := range fields.Len() {
		fd := fields.Get(i)
		name := fd.JSONName()

		property, ok := s.Properties.Get(name)

		if !ok {
			continue
		}

		if !fd.HasPresence() || fd.Cardinality() == protoreflect.Required || slices.Contains(s.Required, name) {
			required = append(required, name)
		}

		// A oneof of one member excludes nothing, so it's described only as nullable.
		if oneof := fd.ContainingOneof(); oneof != nil && !oneof.IsSynthetic() && oneof.Fields().Len() > 1 {
			property.Description = strings.TrimSpace(property.Description + " " + exclusive(oneof))
		}

		if fd.Message() == nil || fd.IsMap() {
			continue
		}

		if fd.IsList() {
			property = property.Items
		}

		if property != nil {
			presence(property, fd.Message())
		}
	}

	s.Required = required
}

// exclusive says that at most one member of a oneof of two or more may be set.
func exclusive(oneof protoreflect.OneofDescriptor) string {
	fields := oneof.Fields()
	names := make([]string, fields.Len())

	for i := range fields.Len() {
		names[i] = fields.Get(i).JSONName()
	}

	others := "the others"

	if len(names) == 2 {
		others = "the other"
	}

	list := strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]

	return "Set at most one of " + list + ", and leave " + others + " null."
}
