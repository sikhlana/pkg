package llmschema_test

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/invopop/jsonschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/llm/llmschema"
)

// strictCases run over both representations the strict pass handles: invopop's schema type and
// JSON text. want is the strict schema, or empty when the pass fails at pointer with err, or with
// ErrOpenObject when err is nil.
var strictCases = []struct {
	name    string
	in      string
	want    string
	pointer string
	err     error
}{
	{
		name: "optional property becomes nullable",
		in:   `{"type": "object", "properties": {"a": {"type": "string"}, "b": {"type": "integer"}}, "required": ["a"]}`,
		want: `{"type": "object", "properties": {"a": {"type": "string"}, "b": {"anyOf": [{"type": "integer"}, {"type": "null"}]}},
			"required": ["a", "b"], "additionalProperties": false}`,
	},
	{
		name: "description and limits stay on the non-null branch",
		in:   `{"type": "object", "properties": {"b": {"type": "string", "description": "B.", "maxLength": 3}}}`,
		want: `{"type": "object", "properties": {"b": {"anyOf": [{"type": "string", "description": "B.", "maxLength": 3}, {"type": "null"}]}},
			"required": ["b"], "additionalProperties": false}`,
	},
	{
		name: "already nullable property isn't wrapped again",
		in:   `{"type": "object", "properties": {"b": {"anyOf": [{"type": "string"}, {"type": "null"}]}}}`,
		want: `{"type": "object", "properties": {"b": {"anyOf": [{"type": "string"}, {"type": "null"}]}},
			"required": ["b"], "additionalProperties": false}`,
	},
	{
		name: "a null branch beside an enum without null is wrapped",
		in: `{"type": "object", "properties": {
				"b": {"anyOf": [{"type": "string"}, {"type": "null"}], "enum": ["x", "y"]},
				"c": {"anyOf": [{"type": "string"}, {"type": "null"}], "enum": ["x", null]}
			}}`,
		want: `{"type": "object", "properties": {
				"b": {"anyOf": [{"anyOf": [{"type": "string"}, {"type": "null"}], "enum": ["x", "y"]}, {"type": "null"}]},
				"c": {"anyOf": [{"type": "string"}, {"type": "null"}], "enum": ["x", null]}
			}, "required": ["b", "c"], "additionalProperties": false}`,
	},
	{
		name: "a null branch beside a const is wrapped",
		in:   `{"type": "object", "properties": {"b": {"anyOf": [{"type": "string"}, {"type": "null"}], "const": "x"}}}`,
		want: `{"type": "object", "properties": {
				"b": {"anyOf": [{"anyOf": [{"type": "string"}, {"type": "null"}], "const": "x"}, {"type": "null"}]}
			}, "required": ["b"], "additionalProperties": false}`,
	},
	{
		name: "a null branch beside a type without null is wrapped",
		in:   `{"type": "object", "properties": {"b": {"type": "string", "anyOf": [{"type": "string"}, {"type": "null"}]}}}`,
		want: `{"type": "object", "properties": {
				"b": {"anyOf": [{"type": "string", "anyOf": [{"type": "string"}, {"type": "null"}]}, {"type": "null"}]}
			}, "required": ["b"], "additionalProperties": false}`,
	},
	{
		name: "nested objects and array items are closed",
		in: `{"type": "object", "properties": {
				"o": {"type": "object", "properties": {"k": {"type": "string"}}},
				"l": {"type": "array", "items": {"type": "object", "properties": {"k": {"type": "string"}}}}
			}, "required": ["o", "l"]}`,
		want: `{"type": "object", "properties": {
				"o": {"type": "object", "properties": {"k": {"anyOf": [{"type": "string"}, {"type": "null"}]}},
					"required": ["k"], "additionalProperties": false},
				"l": {"type": "array", "items": {"type": "object", "properties": {"k": {"anyOf": [{"type": "string"}, {"type": "null"}]}},
					"required": ["k"], "additionalProperties": false}}
			}, "required": ["o", "l"], "additionalProperties": false}`,
	},
	{
		name: "anyOf branches are walked",
		in: `{"type": "object", "properties": {"u": {"anyOf": [
				{"type": "object", "properties": {"k": {"type": "string"}}, "required": ["k"]}, {"type": "null"}
			]}}, "required": ["u"]}`,
		want: `{"type": "object", "properties": {"u": {"anyOf": [
				{"type": "object", "properties": {"k": {"type": "string"}}, "required": ["k"], "additionalProperties": false}, {"type": "null"}
			]}}, "required": ["u"], "additionalProperties": false}`,
	},
	{
		name: "closed object without properties is kept",
		in:   `{"type": "object", "additionalProperties": false}`,
		want: `{"type": "object", "additionalProperties": false}`,
	},
	{
		name: "strict schema is unchanged",
		in:   `{"type": "object", "properties": {"a": {"type": "string"}}, "required": ["a"], "additionalProperties": false}`,
		want: `{"type": "object", "properties": {"a": {"type": "string"}}, "required": ["a"], "additionalProperties": false}`,
	},
	{
		name:    "map",
		in:      `{"type": "object", "properties": {"m": {"type": "object", "additionalProperties": {"type": "string"}}}}`,
		pointer: `"/properties/m"`,
	},
	{
		name:    "additionalProperties true",
		in:      `{"type": "object", "properties": {"a": {"type": "string"}}, "additionalProperties": true}`,
		pointer: `""`,
	},
	{
		name:    "patternProperties",
		in:      `{"type": "object", "properties": {"m": {"type": "object", "patternProperties": {"^[0-9]+$": {"type": "string"}}}}}`,
		pointer: `"/properties/m"`,
	},
	{
		name:    "empty subschema",
		in:      `{"type": "object", "properties": {"x": {"description": "Anything."}}}`,
		pointer: `"/properties/x"`,
	},
	{
		name:    "true subschema",
		in:      `{"type": "object", "properties": {"x": true}}`,
		pointer: `"/properties/x"`,
	},
	{
		name:    "array without items",
		in:      `{"type": "object", "properties": {"l": {"type": "array"}}}`,
		pointer: `"/properties/l"`,
	},
	{
		name:    "object without properties",
		in:      `{"type": "object"}`,
		pointer: `""`,
	},
	{
		name:    "pointer escapes property names",
		in:      `{"type": "object", "properties": {"a/b~c": {"type": "object"}}}`,
		pointer: `"/properties/a~1b~0c"`,
	},
	{
		name: "allOf branches carrying properties",
		in: `{"allOf": [{"type": "object", "properties": {"a": {"type": "string"}}, "required": ["a"]},
			{"type": "object", "properties": {"b": {"type": "string"}}, "required": ["b"]}]}`,
		pointer: `"/allOf"`,
		err:     llmschema.ErrUnsupportedKeyword,
	},
	{
		name:    "allOf without properties",
		in:      `{"type": "object", "properties": {"s": {"allOf": [{"type": "string"}, {"type": "string", "maxLength": 3}]}}}`,
		pointer: `"/properties/s/allOf"`,
		err:     llmschema.ErrUnsupportedKeyword,
	},
	{
		name: "allOf composing references",
		in: `{"$defs": {"A": {"type": "object", "properties": {"a": {"type": "string"}}},
			"B": {"type": "object", "properties": {"b": {"type": "string"}}}},
			"allOf": [{"$ref": "#/$defs/A"}, {"$ref": "#/$defs/B"}]}`,
		pointer: `"/allOf"`,
		err:     llmschema.ErrUnsupportedKeyword,
	},
	{
		name: "ref beside properties",
		in: `{"$defs": {"A": {"type": "object", "properties": {"a": {"type": "string"}}}},
			"$ref": "#/$defs/A", "properties": {"b": {"type": "string"}}}`,
		pointer: `"/$ref"`,
		err:     llmschema.ErrUnsupportedKeyword,
	},
	{
		name: "required follows the properties",
		in:   `{"type": "object", "properties": {}, "required": ["a"]}`,
		want: `{"type": "object", "properties": {}, "additionalProperties": false}`,
	},
	{
		name:    "contains",
		in:      `{"type": "object", "properties": {"l": {"type": "array", "items": {"type": "string"}, "contains": {"type": "string", "maxLength": 3}}}}`,
		pointer: `"/properties/l/contains"`,
		err:     llmschema.ErrUnsupportedKeyword,
	},
	{
		name:    "propertyNames",
		in:      `{"type": "object", "properties": {"a": {"type": "string"}}, "propertyNames": {"maxLength": 3}}`,
		pointer: `"/propertyNames"`,
		err:     llmschema.ErrUnsupportedKeyword,
	},
	{
		name:    "not",
		in:      `{"type": "object", "properties": {"a": {"type": "string", "not": {"const": "x"}}}}`,
		pointer: `"/properties/a/not"`,
		err:     llmschema.ErrUnsupportedKeyword,
	},
	{
		name:    "if then else",
		in:      `{"type": "object", "properties": {"a": {"type": "string"}}, "if": {"type": "object"}}`,
		pointer: `"/if"`,
		err:     llmschema.ErrUnsupportedKeyword,
	},
	{
		name:    "dependent keywords",
		in:      `{"type": "object", "properties": {"a": {"type": "string"}}, "dependentRequired": {"a": ["b"]}}`,
		pointer: `"/dependentRequired"`,
		err:     llmschema.ErrUnsupportedKeyword,
	},
	{
		name:    "dynamicRef",
		in:      `{"type": "object", "properties": {"a": {"$dynamicRef": "#node"}}}`,
		pointer: `"/properties/a/$dynamicRef"`,
		err:     llmschema.ErrUnsupportedKeyword,
	},
	{
		name:    "content keywords",
		in:      `{"type": "object", "properties": {"a": {"type": "string", "contentEncoding": "base64"}}}`,
		pointer: `"/properties/a/contentEncoding"`,
		err:     llmschema.ErrUnsupportedKeyword,
	},
	{
		name: "annotations and limits are kept",
		in: `{"type": "object", "title": "T", "properties": {"a": {"type": "string", "default": "d", "examples": ["e"],
			"$comment": "c", "deprecated": true, "readOnly": true, "minLength": 1, "format": "email"}},
			"minProperties": 1, "maxProperties": 2}`,
		want: `{"type": "object", "title": "T", "properties": {"a": {"anyOf": [{"type": "string", "default": "d", "examples": ["e"],
			"$comment": "c", "deprecated": true, "readOnly": true, "minLength": 1, "format": "email"}, {"type": "null"}]}},
			"minProperties": 1, "maxProperties": 2, "required": ["a"], "additionalProperties": false}`,
	},
	{
		name: "required without properties",
		in:   `{"type": "object", "additionalProperties": false, "required": ["a"]}`,
		want: `{"type": "object", "additionalProperties": false}`,
	},
	{
		name: "discriminated union beside properties",
		in: `{"type": "object", "properties": {"kind": {"type": "string"}}, "oneOf": [
			{"properties": {"kind": {"const": "a"}, "a": {"type": "string"}}, "required": ["kind", "a"]},
			{"properties": {"kind": {"const": "b"}, "b": {"type": "string"}}, "required": ["kind", "b"]}]}`,
		pointer: `"/oneOf"`,
		err:     llmschema.ErrUnsupportedKeyword,
	},
	{
		name:    "anyOf beside properties",
		in:      `{"type": "object", "properties": {"kind": {"type": "string"}}, "anyOf": [{"required": ["kind"]}]}`,
		pointer: `"/anyOf"`,
		err:     llmschema.ErrUnsupportedKeyword,
	},
	{
		name: "oneOf becomes anyOf",
		in:   `{"type": "object", "properties": {"n": {"oneOf": [{"type": "number"}, {"type": "integer"}]}}, "required": ["n"]}`,
		want: `{"type": "object", "properties": {"n": {"anyOf": [{"type": "number"}, {"type": "integer"}]}}, "required": ["n"],
			"additionalProperties": false}`,
	},
	{
		name:    "oneOf beside anyOf",
		in:      `{"type": "object", "properties": {"n": {"oneOf": [{"type": "number"}], "anyOf": [{"type": "integer"}]}}, "required": ["n"]}`,
		pointer: `"/properties/n"`,
		err:     llmschema.ErrOneOfWithAnyOf,
	},
}

func wantErr(err error) error {
	if err == nil {
		return llmschema.ErrOpenObject
	}

	return err
}

func TestStrictSchema(t *testing.T) {
	for _, tt := range strictCases {
		t.Run(tt.name, func(t *testing.T) {
			var s jsonschema.Schema
			require.NoError(t, json.Unmarshal([]byte(tt.in), &s))

			err := llmschema.StrictSchema(&s, "")

			if tt.want == "" {
				require.ErrorIs(t, err, wantErr(tt.err))
				assert.Contains(t, err.Error(), tt.pointer)

				return
			}

			require.NoError(t, err)
			assert.JSONEq(t, tt.want, marshal(t, &s))
		})
	}
}

func TestStrictFragment(t *testing.T) {
	for _, tt := range strictCases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := llmschema.StrictFragment(jsontext.Value(tt.in))

			if tt.want == "" {
				require.ErrorIs(t, err, wantErr(tt.err))
				assert.Contains(t, err.Error(), tt.pointer)

				return
			}

			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(got))
		})
	}
}

// A type naming null isn't in strictCases: invopop's schema holds one type.
func TestStrictFragmentOptionalPropertyAdmitsNull(t *testing.T) {
	for name, tt := range map[string]struct {
		property string
		wrapped  bool
	}{
		"no other keyword":          {`{"type":["string","null"]}`, false},
		"an enum with null":         {`{"type":["string","null"],"enum":["a",null]}`, false},
		"a null const":              {`{"type":["string","null"],"const":null}`, false},
		"a branch that takes null":  {`{"type":["string","null"],"anyOf":[{"type":"string"},{"type":["integer","null"]}]}`, false},
		"a branch by reference":     {`{"type":["string","null"],"anyOf":[{"$ref":"#/$defs/note"}]}`, false},
		"an enum without null":      {`{"type":["string","null"],"enum":["a","b"]}`, true},
		"a const":                   {`{"type":["string","null"],"const":"a"}`, true},
		"no branch that takes null": {`{"type":["string","null"],"oneOf":[{"type":"string"},{"enum":["a"]}]}`, true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := llmschema.StrictFragment(jsontext.Value(
				`{"type":"object","properties":{"b":` + tt.property + `},"$defs":{"note":{"type":["string","null"]}}}`,
			))
			require.NoError(t, err)

			b := member(t, member(t, got, "properties"), "b")

			assert.Equal(t, tt.wrapped, strings.HasSuffix(string(b), `,{"type":"null"}]}`), "%s", b)
			assert.NoError(t, llmschema.Validate(got, []byte(`{"b":null}`)))
		})
	}
}

func TestStrictFragmentLeavesOriginalAlone(t *testing.T) {
	in := jsontext.Value(
		`{"type": "object", "properties": {"a": {"type": "string"}, "b": {"type": "string"}}, "required": ["a"]}`,
	)
	before := canonical(t, in)

	got, err := llmschema.StrictFragment(in)
	require.NoError(t, err)

	assert.Equal(t, before, canonical(t, in))
	assert.JSONEq(t, `["a", "b"]`, string(member(t, got, "required")))
}

func TestStrictFragmentLeavesBooleanOriginalAlone(t *testing.T) {
	in := jsontext.Value(" false ")

	got, err := llmschema.StrictFragment(in)
	require.NoError(t, err)

	assert.Equal(t, "false", string(got))
	assert.Equal(t, " false ", string(in))
}

func TestStrictFragmentFollowsReferencesForClosedness(t *testing.T) {
	got, err := llmschema.StrictFragment(jsontext.Value(`{"type": "object",
		"$defs": {"A": {"type": "object", "properties": {"a": {"type": "string"}}, "required": ["a"]}},
		"properties": {"x": {"$ref": "#/$defs/A", "type": "object"}}, "required": ["x"]}`))
	require.NoError(t, err)

	require.NoError(t, llmschema.Validate(got, []byte(`{"x": {"a": "y"}}`)))
	require.Error(t, llmschema.Validate(got, []byte(`{"x": {"a": "y", "extra": 1}}`)))
}

func TestStrictFragmentOneOfValidatesAsTheWireReadsIt(t *testing.T) {
	got, err := llmschema.StrictFragment(jsontext.Value(
		`{"type": "object", "properties": {"n": {"oneOf": [{"type": "number"}, {"type": "integer"}]}}, "required": ["n"]}`,
	))
	require.NoError(t, err)

	require.NoError(t, llmschema.Validate(got, []byte(`{"n": 5}`)))
}

func TestStrictFragmentRefusesKeywordsOutsideTheAllowlist(t *testing.T) {
	for keyword, schema := range map[string]string{
		"unevaluatedProperties": `{"type": "object", "properties": {"a": {"type": "string"}}, "unevaluatedProperties": false}`,
		"unevaluatedItems":      `{"type": "array", "items": {"type": "string"}, "unevaluatedItems": false}`,
		"foo":                   `{"type": "string", "foo": 1}`,
	} {
		_, err := llmschema.StrictFragment(jsontext.Value(schema))
		require.ErrorIs(t, err, llmschema.ErrUnsupportedKeyword, keyword)
		assert.Contains(t, err.Error(), `"/`+keyword+`"`, keyword)
	}
}

func TestStrictFragmentKeepsVendorExtensions(t *testing.T) {
	got, err := llmschema.StrictFragment(jsontext.Value(`{"type": "string", "x-unit": "seconds"}`))
	require.NoError(t, err)

	assert.JSONEq(t, `{"type": "string", "x-unit": "seconds"}`, string(got))
}

func TestStrictFragmentKeepsOrder(t *testing.T) {
	got, err := llmschema.StrictFragment(
		jsontext.Value(`{"type": "object", "properties": {"reasoning": {"type": "string"},
		"answer": {"type": "object", "properties": {"z": {"type": "string"}, "a": {"type": "string"}}}}}`),
	)
	require.NoError(t, err)

	assert.Equal(t, []string{"reasoning", "answer"}, propertyNames(t, got))

	answer := member(t, member(t, got, "properties"), "answer")
	assert.Equal(t, []string{"z", "a"}, propertyNames(t, member(t, member(t, answer, "anyOf"), "0")))
}

// canonical returns a JSON value marshalled deterministically, so two values compare by content.
func canonical(t *testing.T, v jsontext.Value) string {
	t.Helper()

	var decoded any
	require.NoError(t, json.Unmarshal(v, &decoded))

	return marshal(t, decoded)
}

// member returns one member of a JSON object, or one element of a JSON array by its index.
func member(t *testing.T, v jsontext.Value, name string) jsontext.Value {
	t.Helper()

	if v.Kind() == '[' {
		var elements []jsontext.Value
		require.NoError(t, json.Unmarshal(v, &elements))

		i, err := strconv.Atoi(name)
		require.NoError(t, err)

		return elements[i]
	}

	var members map[string]jsontext.Value
	require.NoError(t, json.Unmarshal(v, &members))

	return members[name]
}

// propertyNames returns the names of a schema's properties in the order its JSON lists them.
func propertyNames(t *testing.T, schema jsontext.Value) []string {
	t.Helper()

	d := jsontext.NewDecoder(bytes.NewReader(member(t, schema, "properties")))

	tok, err := d.ReadToken()
	require.NoError(t, err)
	require.Equal(t, jsontext.Kind('{'), tok.Kind())

	var out []string

	for d.PeekKind() != '}' {
		tok, err = d.ReadToken()
		require.NoError(t, err)

		out = append(out, tok.String())

		require.NoError(t, d.SkipValue())
	}

	return out
}
