package llmschema_test

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/invopop/jsonschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/llm/llmschema"
)

type tagged struct {
	Tags     []string `json:"tags"`
	Category string   `json:"category,omitempty" jsonschema:"description=The category."`
	Items    []item   `json:"items"`
}

func reflectTagged(t *testing.T) *jsonschema.Schema {
	t.Helper()

	s, err := llmschema.Reflect[tagged]()
	require.NoError(t, err)

	return s
}

func TestSetEnumOnArrayProperty(t *testing.T) {
	s := reflectTagged(t)

	require.NoError(t, llmschema.SetEnum(s, []string{"a", "b"}, "tags"))

	assert.JSONEq(t, `{"type": "array", "items": {"type": "string", "enum": ["a", "b"]}}`,
		marshal(t, s.Properties.Value("tags")))
}

func TestSetEnumOnNullableProperty(t *testing.T) {
	s := reflectTagged(t)

	require.NoError(t, llmschema.SetEnum(s, []string{"x"}, "category"))

	assert.JSONEq(t, `{"anyOf": [{"type": "string", "description": "The category.", "enum": ["x"]}, {"type": "null"}]}`,
		marshal(t, s.Properties.Value("category")))
}

func TestSetEnumThroughArrayItems(t *testing.T) {
	s := reflectTagged(t)

	require.NoError(t, llmschema.SetEnum(s, []string{"n"}, "items", "name"))

	assert.JSONEq(t, `{"type": "string", "enum": ["n"]}`,
		marshal(t, s.Properties.Value("items").Items.Properties.Value("name")))
}

func TestSetEnumEmptyChangesNothing(t *testing.T) {
	s := reflectTagged(t)
	before := marshal(t, s)

	require.NoError(t, llmschema.SetEnum(s, nil, "tags"))

	assert.JSONEq(t, before, marshal(t, s))
}

func TestUnknownPathLeavesSchemaAlone(t *testing.T) {
	s := reflectTagged(t)
	before := marshal(t, s)

	err := llmschema.SetEnum(s, []string{"a"}, "items", "missing")
	require.ErrorIs(t, err, llmschema.ErrUnknownPath)

	err = llmschema.Describe(s, "Gone.", "missing")
	require.ErrorIs(t, err, llmschema.ErrUnknownPath)

	assert.JSONEq(t, before, marshal(t, s))
}

func TestDescribe(t *testing.T) {
	s := reflectTagged(t)

	require.NoError(t, llmschema.Describe(s, "Tags to apply.", "tags"))
	require.NoError(t, llmschema.Describe(s, "The one category.", "category"))

	assert.Equal(t, "Tags to apply.", s.Properties.Value("tags").Description)
	assert.JSONEq(t, `{"anyOf": [{"type": "string", "description": "The one category."}, {"type": "null"}]}`,
		marshal(t, s.Properties.Value("category")))
}

func TestSetProperty(t *testing.T) {
	s := reflectTagged(t)

	extra, err := llmschema.Reflect[item]()
	require.NoError(t, err)

	require.NoError(t, llmschema.SetProperty(s, "extra", extra))

	assert.Equal(t, []string{"tags", "category", "items", "extra"}, s.Required)
	assert.JSONEq(
		t,
		`{"type": "object", "properties": {"name": {"type": "string"}}, "required": ["name"], "additionalProperties": false}`,
		marshal(t, s.Properties.Value("extra")),
	)
}

func TestBooleanSchemasStayUntouched(t *testing.T) {
	before := marshal(t, jsonschema.FalseSchema)
	s := reflectTagged(t)

	for _, b := range []*jsonschema.Schema{jsonschema.FalseSchema, jsonschema.TrueSchema} {
		err := llmschema.SetProperty(s, "f", b)
		require.ErrorIs(t, err, llmschema.ErrUnsupportedKeyword)
		assert.Contains(t, err.Error(), `"/properties/f"`)
	}

	s.Properties.Set("f", jsonschema.FalseSchema)
	require.ErrorIs(t, llmschema.Describe(s, "boom", "f"), llmschema.ErrUnknownPath)
	require.ErrorIs(t, llmschema.SetEnum(s, []string{"x"}, "f"), llmschema.ErrUnknownPath)

	assert.Equal(t, before, marshal(t, jsonschema.FalseSchema))
	assert.Empty(t, jsonschema.FalseSchema.Description)
}

func TestSetPropertyMakesTheValueStrict(t *testing.T) {
	s := reflectTagged(t)

	err := llmschema.SetProperty(s, "open", &jsonschema.Schema{Type: "object"})
	require.ErrorIs(t, err, llmschema.ErrOpenObject)
	assert.Contains(t, err.Error(), `"/properties/open"`)
}

func TestObject(t *testing.T) {
	s, err := llmschema.Object(map[string]jsontext.Value{
		"seconds": jsontext.Value(`{"type": "integer", "x-unit": "seconds"}`),
		"answer": jsontext.Value(`{"type": "object", "properties": {"z": {"type": "string"}, "a": {"type": "string"}},
			"required": ["z", "a"]}`),
	})
	require.NoError(t, err)

	got := jsontext.Value(marshal(t, s))

	assert.JSONEq(t, `{
		"type": "object",
		"properties": {
			"answer": {"type": "object", "properties": {"z": {"type": "string"}, "a": {"type": "string"}},
				"required": ["z", "a"], "additionalProperties": false},
			"seconds": {"type": "integer", "x-unit": "seconds"}
		},
		"required": ["answer", "seconds"],
		"additionalProperties": false
	}`, string(got))
	assert.Equal(t, []string{"answer", "seconds"}, propertyNames(t, got))
	assert.Equal(t, []string{"z", "a"}, propertyNames(t, member(t, member(t, got, "properties"), "answer")))
}

func TestObjectRefusesOpenFragments(t *testing.T) {
	_, err := llmschema.Object(map[string]jsontext.Value{"m": jsontext.Value(`{"type": "object"}`)})
	require.ErrorIs(t, err, llmschema.ErrOpenObject)
	assert.Contains(t, err.Error(), `"m"`)
}

func TestFragmentPropertiesAreOpaque(t *testing.T) {
	s, err := llmschema.Object(map[string]jsontext.Value{
		"answer": jsontext.Value(`{"type": "object", "properties": {"a": {"type": "string"}}, "required": ["a"]}`),
	})
	require.NoError(t, err)

	err = llmschema.SetEnum(s, []string{"x"}, "answer", "a")
	require.ErrorIs(t, err, llmschema.ErrUnknownPath)

	err = llmschema.SetEnum(s, nil, "answer", "a")
	require.ErrorIs(t, err, llmschema.ErrUnknownPath)

	err = llmschema.SetEnum(s, nil, "answer")
	require.ErrorIs(t, err, llmschema.ErrUnknownPath)

	require.NoError(t, llmschema.SetProperty(s, "extra", &jsonschema.Schema{Type: "string"}))
	assert.Equal(t, []string{"answer", "extra"}, s.Required)
}

func TestObjectRefusesReferences(t *testing.T) {
	tests := []struct {
		name     string
		fragment string
		pointer  string
	}{
		{
			"local ref and defs",
			`{"type": "object", "properties": {"x": {"$ref": "#/$defs/X"}}, "required": ["x"], "$defs": {"X": {"type": "string"}}}`,
			`"/properties/f/properties/x/$ref"`,
		},
		{"definitions", `{"type": "string", "definitions": {"X": {"type": "string"}}}`, `"/properties/f/definitions"`},
		{
			"ref in unevaluatedProperties",
			`{"type": "object", "properties": {"a": {"type": "string"}}, "unevaluatedProperties": {"$ref": "#/x"}}`,
			`"/properties/f/unevaluatedProperties/$ref"`,
		},
		{
			"ref in contentSchema",
			`{"type": "string", "contentSchema": {"$ref": "other.json"}}`,
			`"/properties/f/contentSchema/$ref"`,
		},
		{
			"ref in items",
			`{"type": "array", "items": {"$ref": "other.json"}}`,
			`"/properties/f/items/$ref"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := llmschema.Object(map[string]jsontext.Value{"f": jsontext.Value(tt.fragment)})
			require.ErrorIs(t, err, llmschema.ErrUnsupportedKeyword)
			assert.Contains(t, err.Error(), tt.pointer)
		})
	}
}

func TestSetPropertyLeavesValueAloneOnFailure(t *testing.T) {
	s := reflectTagged(t)
	value := &jsonschema.Schema{Type: "object", Properties: jsonschema.NewProperties()}
	value.Properties.Set("first", &jsonschema.Schema{Type: "string"})
	value.Properties.Set("open", &jsonschema.Schema{Type: "object"})

	before := marshal(t, value)

	err := llmschema.SetProperty(s, "extra", value)
	require.ErrorIs(t, err, llmschema.ErrOpenObject)

	assert.JSONEq(t, before, marshal(t, value))
	assert.Nil(t, s.Properties.Value("extra"))
}

func TestObjectRefusesNonObjectFragments(t *testing.T) {
	_, err := llmschema.Object(map[string]jsontext.Value{"f": jsontext.Value(`false`)})
	require.ErrorIs(t, err, llmschema.ErrUnsupportedKeyword)
	assert.Contains(t, err.Error(), `"/properties/f"`)
}

func TestSetEnumRefusesNonStrings(t *testing.T) {
	type counted struct {
		Count  int   `json:"count"`
		Counts []int `json:"counts"`
	}

	s, err := llmschema.Reflect[counted]()
	require.NoError(t, err)

	before := marshal(t, s)

	require.ErrorIs(t, llmschema.SetEnum(s, []string{"1"}, "count"), llmschema.ErrNotString)
	require.ErrorIs(t, llmschema.SetEnum(s, []string{"1"}, "counts"), llmschema.ErrNotString)
	assert.JSONEq(t, before, marshal(t, s))
}
