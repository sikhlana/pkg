package httpproblem

import (
	"bytes"
	"encoding/json"
	"maps"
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

	for _, m := range d.definedMembers() {
		if err := write(m.name, m.value); err != nil {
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

// member is a named value in a problem's encoding.
type member struct {
	name  string
	value any
}

// definedMembers returns the defined members to encode, in order, leaving out the empty optional ones.
func (d Details) definedMembers() []member {
	members := make([]member, 0, definedCount)

	if d.Type != "" {
		members = append(members, member{"type", d.Type})
	}

	if d.Code != "" {
		members = append(members, member{"code", d.Code})
	}

	members = append(members, member{"title", d.Title}, member{"status", d.Status})

	if d.Detail != "" {
		members = append(members, member{"detail", d.Detail})
	}

	if d.Instance != "" {
		members = append(members, member{"instance", d.Instance})
	}

	return members
}

// definedCount is the number of defined members.
const definedCount = 6

// isReserved reports whether name is a defined member's, which an extension member can't take.
func isReserved(name string) bool {
	switch name {
	case "type", "code", "title", "status", "detail", "instance":
		return true
	default:
		return false
	}
}
