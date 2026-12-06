package httpproblem

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"reflect"
	"slices"
)

// ContentType is the media type a problem is written with.
const ContentType = "application/problem+json"

// Details is a problem: the RFC 9457 members, code, and extension members flattened beside them when encoded.
type Details struct {
	// Type is a URI reference identifying the kind of problem. It's left out of the encoding when empty.
	Type string

	// Code is the stable identifier clients switch on. It's left out of the encoding when empty.
	Code string

	// Title is a short summary of the kind of problem.
	Title string

	// Status is the HTTP status the problem is written with.
	Status int

	// Detail is the human-readable explanation of this occurrence. It's left out of the encoding when empty.
	Detail string

	// Instance is a URI reference identifying this occurrence. It's left out of the encoding when empty.
	Instance string

	// Extensions are further members, encoded at the top level after the defined ones and sorted by name. A member
	// named type, code, title, status, detail or instance is dropped.
	Extensions map[string]any
}

// MarshalJSON encodes the defined members in the order type, code, title, status, detail, instance, followed by the
// extension members sorted by name, so the same problem always encodes to the same bytes. It fails when an extension
// member can't be encoded.
func (d Details) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer

	buf.WriteByte('{')

	n := 0

	write := func(name string, value any) error {
		b, err := json.Marshal(value)
		if err != nil {
			return err
		}

		if n > 0 {
			buf.WriteByte(',')
		}

		n++

		// A name is always a string, which always encodes.
		k, _ := json.Marshal(name)

		buf.Write(k)
		buf.WriteByte(':')
		buf.Write(b)

		return nil
	}

	for _, m := range definedMembers(&d) {
		if s, ok := m.field.(*string); ok && m.optional && *s == "" {
			continue
		}

		if err := write(m.name, m.field); err != nil {
			return nil, err
		}
	}

	for _, name := range slices.Sorted(maps.Keys(d.Extensions)) {
		if isReserved(name) {
			continue
		}

		if err := write(name, d.Extensions[name]); err != nil {
			return nil, err
		}
	}

	buf.WriteByte('}')

	return buf.Bytes(), nil
}

// UnmarshalJSON decodes a problem body, the inverse of MarshalJSON, replacing every member of d. The defined members
// fill their fields by name. One that's JSON null counts as absent, and one of the wrong JSON type is ignored, as RFC
// 9457 asks: it's dropped, left at the zero value and not moved into Extensions, so a code that isn't a string is
// lost. Status takes any JSON number holding an integer that fits an int, such as 409.0; a fraction is ignored. An
// absent, empty or ignored type is about:blank, as the RFC defines it. Every other member goes into Extensions,
// decoded as encoding/json decodes into any, so numbers are float64. Extensions is nil when there are no other
// members. Any JSON object decodes, even one without title or status, so a caller checks Status before treating the
// result as a problem. A null body leaves d unchanged, as encoding/json does for its own types. Well-formed JSON that
// isn't an object or null fails with a *json.UnmarshalTypeError naming Details, leaving d unchanged.
//
// Embedding Details in a struct promotes MarshalJSON and UnmarshalJSON, taking over that struct's JSON encoding and
// decoding; carry a problem in a named field instead.
func (d *Details) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage

	if err := json.Unmarshal(b, &raw); err != nil {
		if typeErr, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
			typeErr.Type = reflect.TypeFor[Details]()
		}

		return err
	}

	if raw == nil {
		return nil
	}

	var out Details

	for _, m := range definedMembers(&out) {
		v, ok := raw[m.name]

		if !ok {
			continue
		}

		delete(raw, m.name)

		// A member of the wrong JSON type is ignored (RFC 9457 section 3.1), leaving its field at the zero value.
		switch field := m.field.(type) {
		case *int:
			if n, isInt := integral(v); isInt {
				*field = n
			}
		default:
			_ = json.Unmarshal(v, field)
		}
	}

	if out.Type == "" {
		out.Type = aboutBlank
	}

	for name, v := range raw {
		var value any

		// v is a member of an object that already decoded, so it decodes into any.
		_ = json.Unmarshal(v, &value)

		if out.Extensions == nil {
			out.Extensions = make(map[string]any, len(raw))
		}

		out.Extensions[name] = value
	}

	*d = out

	return nil
}

// integral returns the int a JSON number holds, written with or without a fraction or exponent (409, 409.0,
// 4.09e2). It reports false for anything else: a non-number, a fraction, or a value outside int's range.
func integral(v json.RawMessage) (int, bool) {
	var value any

	if err := json.Unmarshal(v, &value); err != nil {
		return 0, false
	}

	f, ok := value.(float64)

	if !ok || f != math.Trunc(f) || f < math.MinInt || f >= math.MaxInt {
		return 0, false
	}

	return int(f), true
}

// member is a defined member in a problem's encoding, with a pointer to its field. An optional one is left out when
// empty.
type member struct {
	name     string
	field    any
	optional bool
}

// definedMembers returns every defined member of d, in encoding order. It's the one list of the defined members' names.
func definedMembers(d *Details) []member {
	return []member{
		{name: "type", field: &d.Type, optional: true},
		{name: "code", field: &d.Code, optional: true},
		{name: "title", field: &d.Title},
		{name: "status", field: &d.Status},
		{name: "detail", field: &d.Detail, optional: true},
		{name: "instance", field: &d.Instance, optional: true},
	}
}

// isReserved reports whether name is a defined member's, which an extension member can't take.
func isReserved(name string) bool {
	return slices.ContainsFunc(definedMembers(&Details{}), func(m member) bool { return m.name == name })
}
