// Package protoschema builds JSON Schemas from protobuf message descriptors, in the shape protojson
// writes and carrying the message's protovalidate rules, so every schema view of a boundary message,
// such as an OpenAPI body or a tool's input, comes from the proto itself.
package protoschema

import (
	"encoding/json"
	"strconv"
	"strings"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"github.com/invopop/jsonschema"
	orderedmap "github.com/pb33f/ordered-map/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

const (
	typeObject  = "object"
	typeArray   = "array"
	typeString  = "string"
	typeInteger = "integer"
	typeNumber  = "number"
	typeBoolean = "boolean"
	typeNull    = "null"
)

const (
	formatInt32    = "int32"
	formatInt64    = "int64"
	formatFloat    = "float"
	formatDouble   = "double"
	formatByte     = "byte"
	formatDateTime = "date-time"
)

// Options shape the schemas a Builder emits.
type Options struct {
	// RefPrefix, when set, makes the built message and every message it reaches a $ref to RefPrefix
	// followed by the message's full proto name, with each referenced message's schema collected
	// once in Definitions. When empty, nested messages are inlined, and a message reached again
	// while it's being inlined becomes an open object, so a recursive message ends.
	RefPrefix string

	// OmitEnumZero leaves an enum's zero value out of its names, for a consumer that must never
	// offer it, such as an LLM's structured output. By default every value is listed, since
	// protojson writes the zero name and the server accepts it.
	OmitEnumZero bool

	// Closed sets additionalProperties to false on every message object. Map fields, well-known
	// open objects and the open object ending an inline cycle stay open.
	Closed bool

	// Comments, when set, holds files built from a descriptor set that kept its source info. Each
	// field's and message's leading .proto comment, found by full name, becomes its schema's
	// description. Generated Go code carries no comments, so without it there are none.
	Comments *protoregistry.Files
}

// Builder builds the JSON Schemas of messages under one set of Options. With a RefPrefix it
// accumulates the messages it referenced, so a document built from several messages holds each
// once. A Builder serves one document and isn't safe for concurrent use; separate Builders share
// no mutable state.
//
// Closed objects all point at jsonschema.FalseSchema, so a consumer that edits emitted schemas in
// place must copy them first.
type Builder struct {
	opts        Options
	definitions jsonschema.Definitions
	inlining    map[protoreflect.FullName]bool
}

// New returns a Builder with no definitions.
func New(opts Options) *Builder {
	return &Builder{
		opts:        opts,
		definitions: jsonschema.Definitions{},
		inlining:    map[protoreflect.FullName]bool{},
	}
}

// Message returns the JSON Schema of a message: a $ref, with the message added to Definitions,
// when the Builder has a RefPrefix, and otherwise the message's object schema with every nested
// message inlined. A well-known type takes the shape protojson gives it, as it does as a field,
// and adds no definition.
func (b *Builder) Message(md protoreflect.MessageDescriptor) *jsonschema.Schema {
	if s := wellKnown(md); s != nil {
		return s
	}

	if b.opts.RefPrefix != "" {
		return b.reference(md)
	}

	s := b.inline(md)
	s.Description = b.comment(md.FullName())

	return s
}

// Definitions returns the object schemas of the messages referenced so far, keyed by full proto
// name. It's empty without a RefPrefix.
func (b *Builder) Definitions() jsonschema.Definitions {
	return b.definitions
}

func (b *Builder) nested(md protoreflect.MessageDescriptor) *jsonschema.Schema {
	if b.opts.RefPrefix != "" {
		return b.reference(md)
	}

	return b.inline(md)
}

func (b *Builder) reference(md protoreflect.MessageDescriptor) *jsonschema.Schema {
	name := string(md.FullName())

	if _, seen := b.definitions[name]; !seen {
		// The placeholder marks the message as seen, so a cycle back to it ends in a $ref.
		b.definitions[name] = &jsonschema.Schema{Type: typeObject}

		s := b.object(md)
		s.Description = b.comment(md.FullName())
		b.definitions[name] = s
	}

	return &jsonschema.Schema{Ref: b.opts.RefPrefix + name}
}

func (b *Builder) inline(md protoreflect.MessageDescriptor) *jsonschema.Schema {
	if b.inlining[md.FullName()] {
		return &jsonschema.Schema{Type: typeObject}
	}

	b.inlining[md.FullName()] = true
	defer delete(b.inlining, md.FullName())

	return b.object(md)
}

func (b *Builder) object(md protoreflect.MessageDescriptor) *jsonschema.Schema {
	s := &jsonschema.Schema{Type: typeObject}

	if b.opts.Closed {
		s.AdditionalProperties = jsonschema.FalseSchema
	}

	fields := md.Fields()

	if fields.Len() == 0 {
		return s
	}

	s.Properties = orderedmap.New[string, *jsonschema.Schema]()

	for i := range fields.Len() {
		fd := fields.Get(i)
		name := fd.JSONName()

		property := b.field(fd)
		property.Description = b.comment(fd.FullName())
		s.Properties.Set(name, property)

		if required(fd) {
			s.Required = append(s.Required, name)
		}
	}

	return s
}

func (b *Builder) field(fd protoreflect.FieldDescriptor) *jsonschema.Schema {
	rules := rulesOf(fd)

	switch {
	case fd.IsMap():
		return &jsonschema.Schema{Type: typeObject, AdditionalProperties: b.value(fd.MapValue())}
	case fd.IsList():
		items := b.value(fd)

		if items.Ref == "" && !ignoredAlways(rules) {
			constrain(items, rules.GetRepeated().GetItems())
		}

		return &jsonschema.Schema{Type: typeArray, Items: items}
	default:
		s := b.value(fd)

		if s.Ref == "" {
			constrain(s, rules)
		}

		return s
	}
}

// value returns the schema of one value of fd, its element's when fd is repeated.
func (b *Builder) value(fd protoreflect.FieldDescriptor) *jsonschema.Schema {
	switch fd.Kind() {
	case protoreflect.BoolKind:
		return &jsonschema.Schema{Type: typeBoolean}
	case protoreflect.StringKind:
		return &jsonschema.Schema{Type: typeString}
	case protoreflect.BytesKind:
		return &jsonschema.Schema{Type: typeString, Format: formatByte}
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return &jsonschema.Schema{Type: typeInteger, Format: formatInt32}
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return &jsonschema.Schema{Type: typeInteger, Format: formatInt64}
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		// protojson writes 64-bit integers as strings.
		return &jsonschema.Schema{Type: typeString, Format: formatInt64}
	case protoreflect.FloatKind:
		return &jsonschema.Schema{Type: typeNumber, Format: formatFloat}
	case protoreflect.DoubleKind:
		return &jsonschema.Schema{Type: typeNumber, Format: formatDouble}
	case protoreflect.EnumKind:
		return b.enum(fd.Enum())
	case protoreflect.MessageKind, protoreflect.GroupKind:
		if s := wellKnown(fd.Message()); s != nil {
			return s
		}

		return b.nested(fd.Message())
	default:
		return &jsonschema.Schema{}
	}
}

func (b *Builder) enum(ed protoreflect.EnumDescriptor) *jsonschema.Schema {
	// protojson writes google.protobuf.NullValue as JSON null, not by its value name.
	if ed.FullName() == "google.protobuf.NullValue" {
		return &jsonschema.Schema{Type: typeNull}
	}

	s := &jsonschema.Schema{Type: typeString}
	values := ed.Values()

	for i := range values.Len() {
		value := values.Get(i)

		if b.opts.OmitEnumZero && value.Number() == 0 {
			continue
		}

		s.Enum = append(s.Enum, string(value.Name()))
	}

	return s
}

// comment returns the leading comment of the named descriptor in Options.Comments, each line
// stripped of the single space after its slashes and the whole trimmed, or "" when there's none.
func (b *Builder) comment(name protoreflect.FullName) string {
	if b.opts.Comments == nil {
		return ""
	}

	d, err := b.opts.Comments.FindDescriptorByName(name)
	if err != nil {
		return ""
	}

	lines := strings.Split(d.ParentFile().SourceLocations().ByDescriptor(d).LeadingComments, "\n")

	for i, line := range lines {
		lines[i] = strings.TrimPrefix(line, " ")
	}

	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// wellKnown returns the shape of a message protojson encodes specially, or nil for any other
// message, google.protobuf ones included, which protojson encodes by its fields.
func wellKnown(md protoreflect.MessageDescriptor) *jsonschema.Schema {
	switch md.FullName() {
	case "google.protobuf.Timestamp":
		return &jsonschema.Schema{Type: typeString, Format: formatDateTime}
	case "google.protobuf.Duration", "google.protobuf.FieldMask", "google.protobuf.StringValue":
		return &jsonschema.Schema{Type: typeString}
	case "google.protobuf.BoolValue":
		return &jsonschema.Schema{Type: typeBoolean}
	case "google.protobuf.Int32Value":
		return &jsonschema.Schema{Type: typeInteger, Format: formatInt32}
	case "google.protobuf.UInt32Value":
		return &jsonschema.Schema{Type: typeInteger, Format: formatInt64}
	case "google.protobuf.Int64Value", "google.protobuf.UInt64Value":
		return &jsonschema.Schema{Type: typeString, Format: formatInt64}
	case "google.protobuf.FloatValue":
		return &jsonschema.Schema{Type: typeNumber, Format: formatFloat}
	case "google.protobuf.DoubleValue":
		return &jsonschema.Schema{Type: typeNumber, Format: formatDouble}
	case "google.protobuf.BytesValue":
		return &jsonschema.Schema{Type: typeString, Format: formatByte}
	case "google.protobuf.ListValue":
		return &jsonschema.Schema{Type: typeArray}
	case "google.protobuf.Value":
		return &jsonschema.Schema{}
	case "google.protobuf.Struct", "google.protobuf.Any":
		return &jsonschema.Schema{Type: typeObject}
	default:
		return nil
	}
}

// required reports whether the field belongs in its message's required list: it's marked
// required, or it has no presence, its rules apply at the zero value, and it must be non-empty.
func required(fd protoreflect.FieldDescriptor) bool {
	r := rulesOf(fd)

	if r == nil || ignoredAlways(r) {
		return false
	}

	if r.GetRequired() {
		return true
	}

	if fd.HasPresence() || r.GetIgnore() == validate.Ignore_IGNORE_IF_ZERO_VALUE {
		return false
	}

	return r.GetString().GetMinLen() > 0 || r.GetRepeated().GetMinItems() > 0 || r.GetMap().GetMinPairs() > 0
}

// constrain carries a value's string length and pattern rules and its int32, int64 and uint32
// bounds, an exclusive bound written as its inclusive neighbour.
func constrain(s *jsonschema.Schema, r *validate.FieldRules) {
	if r == nil || ignoredAlways(r) {
		return
	}

	if sr := r.GetString(); sr != nil {
		if sr.HasMinLen() {
			s.MinLength = new(sr.GetMinLen())
		}

		if sr.HasMaxLen() {
			s.MaxLength = new(sr.GetMaxLen())
		}

		s.Pattern = sr.GetPattern()
	}

	var lo, hi *int64

	switch {
	case r.GetInt32() != nil:
		x := r.GetInt32()
		lo = bound(x.HasGte(), int64(x.GetGte()), x.HasGt(), int64(x.GetGt())+1)
		hi = bound(x.HasLte(), int64(x.GetLte()), x.HasLt(), int64(x.GetLt())-1)
	case r.GetInt64() != nil:
		x := r.GetInt64()
		lo = bound(x.HasGte(), x.GetGte(), x.HasGt(), x.GetGt()+1)
		hi = bound(x.HasLte(), x.GetLte(), x.HasLt(), x.GetLt()-1)
	case r.GetUint32() != nil:
		x := r.GetUint32()
		lo = bound(x.HasGte(), int64(x.GetGte()), x.HasGt(), int64(x.GetGt())+1)
		hi = bound(x.HasLte(), int64(x.GetLte()), x.HasLt(), int64(x.GetLt())-1)
	}

	// A lower bound above the upper is protovalidate's outside-the-range form, which minimum and
	// maximum can't express.
	if lo != nil && hi != nil && *lo > *hi {
		return
	}

	if lo != nil {
		s.Minimum = json.Number(strconv.FormatInt(*lo, 10))
	}

	if hi != nil {
		s.Maximum = json.Number(strconv.FormatInt(*hi, 10))
	}
}

func bound(hasInclusive bool, inclusive int64, hasExclusive bool, adjusted int64) *int64 {
	switch {
	case hasInclusive:
		return &inclusive
	case hasExclusive:
		return &adjusted
	default:
		return nil
	}
}

func ignoredAlways(r *validate.FieldRules) bool {
	return r.GetIgnore() == validate.Ignore_IGNORE_ALWAYS
}

func rulesOf(fd protoreflect.FieldDescriptor) *validate.FieldRules {
	opts := fd.Options()

	if opts == nil || !proto.HasExtension(opts, validate.E_Field) {
		return nil
	}

	r, _ := proto.GetExtension(opts, validate.E_Field).(*validate.FieldRules)

	return r
}
