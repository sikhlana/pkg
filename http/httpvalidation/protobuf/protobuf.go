// Package protobuf plugs a protovalidate validator into an fx app's routers. List Module once and every router's
// c.Validate checks proto messages against their buf.validate constraints, naming each failing field by its proto3
// JSON name, as protojson and protobuf-es write it.
package protobuf

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"buf.build/go/protovalidate"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"go.saifmahmud.name/pkg/http/httpvalidation"
)

// Validator checks proto messages against their protovalidate constraints, and supports nothing else. It's safe for
// concurrent use.
type Validator struct {
	validator protovalidate.Validator
}

// NewValidator returns a Validator over one protovalidate validator, which compiles each message type's constraints
// the first time it meets one and keeps them.
func NewValidator() (*Validator, error) {
	v, err := protovalidate.New()
	if err != nil {
		return nil, fmt.Errorf("building protovalidate validator: %w", err)
	}

	return &Validator{validator: v}, nil
}

// Supports reports whether v is a proto.Message.
func (v *Validator) Supports(value any) bool {
	_, ok := value.(proto.Message)

	return ok
}

// Validate checks v when it's a [proto.Message], and returns an [*httpvalidation.Error] with an entry per violation, or
// nil. Each entry names its field by its full path: a name segment for each field, by its proto3 JSON name, and each
// oneof, by its proto name; an index segment for each list index; and a name segment for each map key, a string key
// as it is, an integer key in decimal and a bool key as true or false. It leaves the path out for a rule on the
// message as a whole. Its in is body, its rule the constraint's id, and its param the constraint's value when that's a
// single number or string, or bool.const's bool; a flag constraint such as required carries none. The constraint's
// message is left out: a client translates the rule. A constraint that can't be compiled or evaluated is returned as
// protovalidate reported it, so it renders as a 500. ctx isn't used: protovalidate takes none.
func (v *Validator) Validate(_ context.Context, value any) error {
	m, ok := value.(proto.Message)

	if !ok {
		return nil
	}

	err := v.validator.Validate(m)

	verr, ok := errors.AsType[*protovalidate.ValidationError](err)

	if !ok {
		return err
	}

	md := m.ProtoReflect().Descriptor()
	fields := make([]httpvalidation.FieldError, 0, len(verr.Violations))

	for _, violation := range verr.Violations {
		fields = append(fields, httpvalidation.FieldError{
			Path:  fieldPath(md, violation.Proto.GetField().GetElements()),
			In:    httpvalidation.InBody,
			Rule:  violation.Proto.GetRuleId(),
			Param: param(violation.RuleValue, violation.RuleDescriptor),
		})
	}

	return &httpvalidation.Error{Fields: fields}
}

// fieldPath builds the path a violation's path elements lead to from a message of type md.
func fieldPath(md protoreflect.MessageDescriptor, elements []*validate.FieldPathElement) httpvalidation.Path {
	var path httpvalidation.Path

	for _, el := range elements {
		var fd protoreflect.FieldDescriptor

		if md != nil && el.HasFieldNumber() {
			fd = md.Fields().ByNumber(protoreflect.FieldNumber(el.GetFieldNumber()))
		}

		name := el.GetFieldName()

		if fd != nil {
			name = fd.JSONName()
		}

		path = append(path, httpvalidation.NameSegment(name))

		if el.HasSubscript() {
			path = append(path, subscript(el))
		}

		md = next(fd, el.HasSubscript())
	}

	return path
}

// subscript returns el's list index as an index segment, or its map key as a name segment: a string key as it is, an
// integer key in decimal and a bool key as true or false.
func subscript(el *validate.FieldPathElement) httpvalidation.Segment {
	switch el.WhichSubscript() {
	case validate.FieldPathElement_Index_case:
		return httpvalidation.IndexSegment(int(el.GetIndex())) //nolint:gosec // a list index fits an int
	case validate.FieldPathElement_BoolKey_case:
		return httpvalidation.NameSegment(strconv.FormatBool(el.GetBoolKey()))
	case validate.FieldPathElement_IntKey_case:
		return httpvalidation.NameSegment(strconv.FormatInt(el.GetIntKey(), 10))
	case validate.FieldPathElement_UintKey_case:
		return httpvalidation.NameSegment(strconv.FormatUint(el.GetUintKey(), 10))
	case validate.FieldPathElement_StringKey_case:
		return httpvalidation.NameSegment(el.GetStringKey())
	case validate.FieldPathElement_Subscript_not_set_case:
	}

	return httpvalidation.NameSegment("")
}

// next returns the message type a path continues into past field fd, through its element when subscripted, or nil
// when it holds no message.
func next(fd protoreflect.FieldDescriptor, subscripted bool) protoreflect.MessageDescriptor {
	if fd == nil {
		return nil
	}

	if fd.IsMap() {
		if subscripted {
			return fd.MapValue().Message()
		}

		return nil
	}

	return fd.Message()
}

// boolConst is the one constraint whose bool value is a parameter, the value a field must hold. Every other bool
// constraint, such as required or string.email, is a flag whose true only switches the rule on.
const boolConst protoreflect.FullName = "buf.validate.BoolRules.const"

// param formats a constraint's value when it's a single number or string, or bool.const's bool, and returns empty
// otherwise. rule is the constraint's descriptor, nil for one without a value.
func param(v protoreflect.Value, rule protoreflect.FieldDescriptor) string {
	if !v.IsValid() {
		return ""
	}

	switch x := v.Interface().(type) {
	case bool:
		if rule == nil || rule.FullName() != boolConst {
			return ""
		}

		return strconv.FormatBool(x)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint32:
		return strconv.FormatUint(uint64(x), 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case string:
		return x
	default:
		return ""
	}
}
