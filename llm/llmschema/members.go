package llmschema

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"slices"
	"strings"
)

// member is one name and raw value of a JSON object, so a walk can rewrite a schema while keeping
// its members in their declared order.
type member struct {
	name  string
	value jsontext.Value
}

// readObject splits a JSON object into its members, in order.
func readObject(v jsontext.Value) ([]member, error) {
	d := jsontext.NewDecoder(bytes.NewReader(v))

	start, err := d.ReadToken()
	if err != nil {
		return nil, err
	}

	if start.Kind() != '{' {
		return nil, errors.New("schema node isn't an object")
	}

	var (
		out   []member
		tok   jsontext.Token
		value jsontext.Value
	)

	for d.PeekKind() != '}' {
		if tok, err = d.ReadToken(); err != nil {
			return nil, err
		}

		// The token is only valid until the next read.
		name := tok.String()

		if value, err = d.ReadValue(); err != nil {
			return nil, err
		}

		out = append(out, member{name: name, value: value.Clone()})
	}

	return out, nil
}

// readArray splits a JSON array into its elements, in order.
func readArray(v jsontext.Value) ([]jsontext.Value, error) {
	d := jsontext.NewDecoder(bytes.NewReader(v))

	start, err := d.ReadToken()
	if err != nil {
		return nil, err
	}

	if start.Kind() != '[' {
		return nil, errors.New("schema keyword isn't an array")
	}

	var (
		out   []jsontext.Value
		value jsontext.Value
	)

	for d.PeekKind() != ']' {
		if value, err = d.ReadValue(); err != nil {
			return nil, err
		}

		out = append(out, value.Clone())
	}

	return out, nil
}

func writeObject(members []member) jsontext.Value {
	out := []byte{'{'}

	for i, m := range members {
		if i > 0 {
			out = append(out, ',')
		}

		out = appendString(out, m.name)
		out = append(out, ':')
		out = append(out, m.value...)
	}

	return append(out, '}')
}

func writeArray(values []jsontext.Value) jsontext.Value {
	out := []byte{'['}

	for i, v := range values {
		if i > 0 {
			out = append(out, ',')
		}

		out = append(out, v...)
	}

	return append(out, ']')
}

func stringValue(s string) jsontext.Value {
	return appendString(nil, s)
}

func appendString(dst []byte, s string) []byte {
	// Names and strings here come from a decoded document or from this package, so they're valid UTF-8.
	out, _ := jsontext.AppendQuote(dst, s)

	return out
}

// lookup returns the value of the named member and its index, or -1 when it's absent.
func lookup(members []member, name string) (jsontext.Value, int) {
	i := slices.IndexFunc(members, func(m member) bool { return m.name == name })

	if i < 0 {
		return nil, -1
	}

	return members[i].value, i
}

// put replaces the named member's value in place, or appends the member when it's absent.
func put(members []member, name string, value jsontext.Value) []member {
	if _, i := lookup(members, name); i >= 0 {
		members[i].value = value

		return members
	}

	return append(members, member{name: name, value: value})
}

// unquote decodes a JSON string value, or returns "" for any other value.
func unquote(v jsontext.Value) string {
	if v.Kind() != '"' {
		return ""
	}

	tok, err := jsontext.NewDecoder(bytes.NewReader(v)).ReadToken()
	if err != nil {
		return ""
	}

	return tok.String()
}

// pointer appends RFC 6901 reference tokens to a JSON Pointer.
func pointer(base string, tokens ...string) string {
	var b strings.Builder

	b.WriteString(base)

	for _, tok := range tokens {
		b.WriteByte('/')
		b.WriteString(strings.ReplaceAll(strings.ReplaceAll(tok, "~", "~0"), "/", "~1"))
	}

	return b.String()
}
