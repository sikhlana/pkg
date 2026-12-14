package llmschema_test

import (
	stdjson "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/invopop/jsonschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/llm/llmschema"
)

const limited = `{"type": "object", "properties": {
	"summary": {"type": "string", "description": "Short summary.", "maxLength": 80},
	"score": {"type": "integer", "minimum": 1},
	"choice": {"oneOf": [{"type": "string"}, {"type": "integer"}]}
}, "required": ["summary", "score", "choice"], "additionalProperties": false}`

func TestWireAnthropic(t *testing.T) {
	in := jsontext.Value(limited)
	before := canonical(t, in)

	got, err := llmschema.Wire(llmschema.Anthropic, in)
	require.NoError(t, err)

	assert.JSONEq(t, `{"type": "object", "properties": {
		"summary": {"type": "string", "description": "Short summary. At most 80 characters long."},
		"score": {"type": "integer", "description": "At least 1."},
		"choice": {"anyOf": [{"type": "string"}, {"type": "integer"}]}
	}, "required": ["summary", "score", "choice"], "additionalProperties": false}`, string(got))
	assert.Equal(t, before, canonical(t, in))
}

func TestWireOpenAI(t *testing.T) {
	got, err := llmschema.Wire(llmschema.OpenAI, jsontext.Value(limited))
	require.NoError(t, err)

	assert.JSONEq(t, `{"type": "object", "properties": {
		"summary": {"type": "string", "description": "Short summary. At most 80 characters long."},
		"score": {"type": "integer", "minimum": 1},
		"choice": {"anyOf": [{"type": "string"}, {"type": "integer"}]}
	}, "required": ["summary", "score", "choice"], "additionalProperties": false}`, string(got))
}

func TestWireOpenAIRenamesReflectedOneOf(t *testing.T) {
	type tagged struct {
		N *string `json:"n" jsonschema:"nullable"`
	}

	s, err := llmschema.Reflect[tagged]()
	require.NoError(t, err)

	got, err := llmschema.Wire(llmschema.OpenAI, s)
	require.NoError(t, err)

	assert.JSONEq(
		t,
		`{"anyOf": [{"type": "string"}, {"type": "null"}]}`,
		string(member(t, member(t, got, "properties"), "n")),
	)
}

func TestWireReportsReadErrorsOnce(t *testing.T) {
	_, err := llmschema.Wire(llmschema.OpenAI, jsontext.Value(`{"type": "object", "properties": {`))
	require.Error(t, err)

	assert.Equal(t, 1, strings.Count(err.Error(), "reading schema"), err.Error())
	assert.Contains(t, err.Error(), "reading schema: jsontext:")
}

func TestWireDescribesEveryRemovedLimit(t *testing.T) {
	in := jsontext.Value(`{"type": "object", "properties": {
		"text": {"type": "string", "minLength": 1, "pattern": "^[A-Z]\\d"},
		"n": {"type": "number", "maximum": 9.5, "exclusiveMinimum": 0, "exclusiveMaximum": 10, "multipleOf": 0.5},
		"list": {"type": "array", "items": {"type": "string"}, "minItems": 2, "maxItems": 1, "uniqueItems": true},
		"loose": {"type": "array", "items": {"type": "string"}, "uniqueItems": false}
	}, "required": ["text", "n", "list", "loose"], "additionalProperties": false}`)

	anthropic, err := llmschema.Wire(llmschema.Anthropic, in)
	require.NoError(t, err)

	properties := member(t, anthropic, "properties")
	assert.JSONEq(t, `{"type": "string", "pattern": "^[A-Z]\\d", "description": "At least 1 character long."}`,
		string(member(t, properties, "text")))
	assert.JSONEq(
		t,
		`{"type": "number", "description": "At most 9.5. Greater than 0. Less than 10. A multiple of 0.5."}`,
		string(member(t, properties, "n")),
	)
	assert.JSONEq(
		t,
		`{"type": "array", "items": {"type": "string"}, "description": "At least 2 items. At most 1 item. Items are unique."}`,
		string(member(t, properties, "list")),
	)
	assert.JSONEq(t, `{"type": "array", "items": {"type": "string"}}`, string(member(t, properties, "loose")))

	openai, err := llmschema.Wire(llmschema.OpenAI, in)
	require.NoError(t, err)

	assert.JSONEq(
		t,
		`{"type": "string", "description": "At least 1 character long. Matches the regular expression \"^[A-Z]\\\\d\"."}`,
		string(member(t, member(t, openai, "properties"), "text")),
	)
}

func TestWireSaysNothingForLimitsOfZero(t *testing.T) {
	in := jsontext.Value(`{"type": "object", "properties": {
		"text": {"type": "string", "minLength": 0},
		"list": {"type": "array", "items": {"type": "string"}, "minItems": 0}
	}, "required": ["text", "list"], "additionalProperties": false}`)

	got, err := llmschema.Wire(llmschema.Anthropic, in)
	require.NoError(t, err)

	properties := member(t, got, "properties")
	assert.JSONEq(t, `{"type": "string"}`, string(member(t, properties, "text")))
	assert.JSONEq(t, `{"type": "array", "items": {"type": "string"}}`, string(member(t, properties, "list")))
}

func TestWireDescribesPropertyCounts(t *testing.T) {
	in := jsontext.Value(`{"type": "object", "properties": {
		"o": {"type": "object", "properties": {"a": {"type": "string"}}, "required": ["a"], "additionalProperties": false,
			"minProperties": 1, "maxProperties": 2}
	}, "required": ["o"], "additionalProperties": false}`)

	for _, provider := range []string{llmschema.OpenAI, llmschema.Anthropic} {
		got, err := llmschema.Wire(provider, in)
		require.NoError(t, err)

		assert.JSONEq(
			t,
			`{"type": "object", "properties": {"a": {"type": "string"}}, "required": ["a"], "additionalProperties": false,
			"description": "At least 1 property. At most 2 properties."}`,
			string(member(t, member(t, got, "properties"), "o")),
			provider,
		)
	}
}

func TestWireDropsAnnotationsAndVendorExtensions(t *testing.T) {
	in := jsontext.Value(`{"type": "object", "$schema": "https://json-schema.org/draft/2020-12/schema", "$id": "urn:x",
		"properties": {"a": {"type": "string", "title": "A", "default": "d", "examples": ["e"], "$comment": "c",
		"deprecated": true, "readOnly": true, "writeOnly": false, "x-unit": "s"}},
		"required": ["a"], "additionalProperties": false}`)

	for provider, a := range map[string]string{
		llmschema.OpenAI:    `{"type": "string", "title": "A", "description": "Defaults to \"d\"."}`,
		llmschema.Anthropic: `{"type": "string", "title": "A", "default": "d"}`,
	} {
		got, err := llmschema.Wire(provider, in)
		require.NoError(t, err)

		assert.JSONEq(
			t,
			`{"type": "object", "properties": {"a": `+a+`}, "required": ["a"], "additionalProperties": false}`,
			string(got),
			provider,
		)
	}
}

func TestWireRefusesKeywordsOutsideTheAllowlist(t *testing.T) {
	for _, keyword := range []string{"allOf", "unevaluatedProperties", "patternProperties", "$dynamicRef", "contains", "foo"} {
		in := jsontext.Value(`{"type": "object", "properties": {"a": {"type": "string"}}, "required": ["a"],
			"additionalProperties": false, "` + keyword + `": {}}`)

		for _, provider := range []string{llmschema.OpenAI, llmschema.Anthropic} {
			_, err := llmschema.Wire(provider, in)
			require.ErrorIs(t, err, llmschema.ErrUnsupportedKeyword, keyword+" "+provider)
			assert.Contains(t, err.Error(), `"/`+keyword+`"`, keyword)
		}
	}
}

func TestWireQuotesRemovedPatterns(t *testing.T) {
	in := jsontext.Value(`{"type": "object", "properties": {"p": {"type": "string", "pattern": "^a\"b$"}},
		"required": ["p"], "additionalProperties": false}`)

	got, err := llmschema.Wire(llmschema.OpenAI, in)
	require.NoError(t, err)

	var p struct {
		Description string `json:"description"`
	}
	require.NoError(t, json.Unmarshal(member(t, member(t, got, "properties"), "p"), &p))
	assert.Equal(t, `Matches the regular expression "^a\"b$".`, p.Description)
}

func TestWireMovesDefaultIntoTheDescriptionForOpenAI(t *testing.T) {
	in := jsontext.Value(
		`{"type": "object", "properties": {"n": {"type": "integer", "default": 0}, "s": {"type": "string", "default": "x"}},
		"required": ["n", "s"], "additionalProperties": false}`,
	)

	openai, err := llmschema.Wire(llmschema.OpenAI, in)
	require.NoError(t, err)

	properties := member(t, openai, "properties")
	assert.JSONEq(t, `{"type": "integer", "description": "Defaults to 0."}`, string(member(t, properties, "n")))
	assert.JSONEq(t, `{"type": "string", "description": "Defaults to \"x\"."}`, string(member(t, properties, "s")))

	anthropic, err := llmschema.Wire(llmschema.Anthropic, in)
	require.NoError(t, err)
	assert.JSONEq(t, `{"type": "integer", "default": 0}`, string(member(t, member(t, anthropic, "properties"), "n")))
}

func TestDraftFormsAreRefused(t *testing.T) {
	for keyword, schema := range map[string]string{
		"items":            `{"type": "object", "properties": {"l": {"type": "array", "items": [{"type": "string"}]}}, "required": ["l"], "additionalProperties": false}`,
		"exclusiveMinimum": `{"type": "object", "properties": {"n": {"type": "number", "minimum": 0, "exclusiveMinimum": true}}, "required": ["n"], "additionalProperties": false}`,
		"exclusiveMaximum": `{"type": "object", "properties": {"n": {"type": "number", "maximum": 9, "exclusiveMaximum": false}}, "required": ["n"], "additionalProperties": false}`,
	} {
		_, err := llmschema.StrictFragment(jsontext.Value(schema))
		require.ErrorIs(t, err, llmschema.ErrUnsupportedKeyword, keyword)
		assert.Contains(t, err.Error(), "/"+keyword+`"`, keyword)

		for _, provider := range []string{llmschema.OpenAI, llmschema.Anthropic} {
			_, err = llmschema.Wire(provider, jsontext.Value(schema))
			require.ErrorIs(t, err, llmschema.ErrUnsupportedKeyword, keyword+" "+provider)
		}
	}
}

func TestWireDropsUnsupportedFormats(t *testing.T) {
	in := jsontext.Value(`{"type": "object", "properties": {
		"id": {"type": "string", "format": "int64"},
		"at": {"type": "string", "format": "date-time"},
		"link": {"type": "string", "format": "uri"}
	}, "required": ["id", "at", "link"], "additionalProperties": false}`)

	for _, provider := range []string{llmschema.OpenAI, llmschema.Anthropic} {
		got, err := llmschema.Wire(provider, in)
		require.NoError(t, err)

		properties := member(t, got, "properties")
		assert.JSONEq(
			t,
			`{"type": "string", "description": "Format: int64."}`,
			string(member(t, properties, "id")),
			provider,
		)
		assert.JSONEq(t, `{"type": "string", "format": "date-time"}`, string(member(t, properties, "at")), provider)
	}

	openai, err := llmschema.Wire(llmschema.OpenAI, in)
	require.NoError(t, err)
	assert.JSONEq(
		t,
		`{"type": "string", "description": "Format: uri."}`,
		string(member(t, member(t, openai, "properties"), "link")),
	)
}

type ordered struct {
	Reasoning string `json:"reasoning"`
	Answer    string `json:"answer,omitempty" jsonschema:"maxLength=80,description=The answer."`
}

func TestWireKeepsPropertyOrder(t *testing.T) {
	fragment, err := llmschema.StrictFragment(jsontext.Value(
		`{"type": "object", "properties": {"reasoning": {"type": "string"}, "answer": {"type": "string"}}}`))
	require.NoError(t, err)

	reflected, err := llmschema.Reflect[ordered]()
	require.NoError(t, err)

	for _, provider := range []string{llmschema.OpenAI, llmschema.Anthropic} {
		for _, schema := range []any{fragment, reflected} {
			first, firstErr := llmschema.Wire(provider, schema)
			require.NoError(t, firstErr)

			second, secondErr := llmschema.Wire(provider, schema)
			require.NoError(t, secondErr)

			assert.Equal(t, []string{"reasoning", "answer"}, propertyNames(t, first))
			assert.Equal(t, string(first), string(second))
		}
	}
}

func TestWireDescribesNullableLimitOnNonNullBranch(t *testing.T) {
	s, err := llmschema.Reflect[ordered]()
	require.NoError(t, err)

	before := marshal(t, s)

	for _, provider := range []string{llmschema.OpenAI, llmschema.Anthropic} {
		got, wireErr := llmschema.Wire(provider, s)
		require.NoError(t, wireErr)

		assert.JSONEq(
			t,
			`{"anyOf": [{"type": "string", "description": "The answer. At most 80 characters long."}, {"type": "null"}]}`,
			string(member(t, member(t, got, "properties"), "answer")),
			provider,
		)
	}

	assert.JSONEq(t, before, marshal(t, s))
}

func TestWireKeepsFragmentOrderInsideObject(t *testing.T) {
	s, err := llmschema.Object(map[string]jsontext.Value{
		"answer": jsontext.Value(`{"type": "object", "properties": {"z": {"type": "string"}, "a": {"type": "string"}},
			"required": ["z", "a"]}`),
	})
	require.NoError(t, err)

	got, err := llmschema.Wire(llmschema.Anthropic, s)
	require.NoError(t, err)

	assert.Equal(t, []string{"z", "a"}, propertyNames(t, member(t, member(t, got, "properties"), "answer")))
}

func TestWireFailures(t *testing.T) {
	tests := []struct {
		name     string
		provider string
		schema   string
		err      error
		pointer  string
	}{
		{"unknown provider", "gemini", limited, llmschema.ErrUnknownProvider, `"gemini"`},
		{"root not object", llmschema.OpenAI, `{"type": "string"}`, llmschema.ErrRootNotObject, ""},
		{"boolean root", llmschema.OpenAI, `true`, llmschema.ErrRootNotObject, ""},
		{
			"allOf on openai", llmschema.OpenAI,
			`{"type": "object", "allOf": [{"properties": {"a": {"type": "string"}}}]}`,
			llmschema.ErrUnsupportedKeyword, `"/allOf"`,
		},
		{
			"not on anthropic", llmschema.Anthropic,
			`{"type": "object", "properties": {"a": {"type": "string", "not": {"const": "x"}}}}`,
			llmschema.ErrUnsupportedKeyword, `"/properties/a/not"`,
		},
		{
			"not on openai", llmschema.OpenAI,
			`{"type": "object", "properties": {"a": {"type": "string", "not": {"const": "x"}}}}`,
			llmschema.ErrUnsupportedKeyword, `"/properties/a/not"`,
		},
		{
			"if on openai", llmschema.OpenAI,
			`{"type": "object", "if": {"properties": {"a": {"const": "x"}}}, "then": {"required": ["a"]}}`,
			llmschema.ErrUnsupportedKeyword, `"/if"`,
		},
		{
			"if on anthropic", llmschema.Anthropic,
			`{"type": "object", "properties": {"a": {"type": "string"}}, "if": {"properties": {"a": {"const": "x"}}}}`,
			llmschema.ErrUnsupportedKeyword, `"/if"`,
		},
		{
			"oneOf beside anyOf", llmschema.Anthropic,
			`{"type": "object", "properties": {"a": {"oneOf": [{"type": "string"}], "anyOf": [{"type": "integer"}]}}}`,
			llmschema.ErrOneOfWithAnyOf, `"/properties/a"`,
		},
		{
			"oneOf beside anyOf on openai", llmschema.OpenAI,
			`{"type": "object", "properties": {"a": {"oneOf": [{"type": "string"}], "anyOf": [{"type": "integer"}]}}}`,
			llmschema.ErrOneOfWithAnyOf, `"/properties/a"`,
		},
		{
			"anyOf beside type",
			llmschema.Anthropic,
			`{"type": "object", "properties": {"a": {"type": "string", "anyOf": [{"maxLength": 3}, {"minLength": 5}]}}}`,
			llmschema.ErrAnyOfWithSiblings,
			`"/properties/a"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := llmschema.Wire(tt.provider, jsontext.Value(tt.schema))
			require.ErrorIs(t, err, tt.err)
			assert.Contains(t, err.Error(), tt.pointer)
		})
	}
}

func TestWireAllowsAnyOfBesideTypeOnOpenAI(t *testing.T) {
	_, err := llmschema.Wire(
		llmschema.OpenAI,
		jsontext.Value(
			`{"type": "object", "properties": {"a": {"type": "string", "anyOf": [{"maxLength": 3}, {"minLength": 5}]}}}`,
		),
	)
	require.NoError(t, err)
}

func TestWireTakesInvopopSchemas(t *testing.T) {
	s := &jsonschema.Schema{
		Type:                 "object",
		Properties:           jsonschema.NewProperties(),
		AdditionalProperties: jsonschema.FalseSchema,
	}
	s.Properties.Set("n", &jsonschema.Schema{Type: "integer", Maximum: "3"})

	got, err := llmschema.Wire(llmschema.Anthropic, s)
	require.NoError(t, err)

	assert.JSONEq(
		t,
		`{"type": "object", "properties": {"n": {"type": "integer", "description": "At most 3."}}, "additionalProperties": false}`,
		string(got),
	)
}

func TestWireAndValidateTakeJSONBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema.json")
	require.NoError(t, os.WriteFile(path, []byte(limited), 0o600))

	raw, err := os.ReadFile(path)
	require.NoError(t, err)

	for _, schema := range []any{raw, stdjson.RawMessage(raw)} {
		got, wireErr := llmschema.Wire(llmschema.OpenAI, schema)
		require.NoError(t, wireErr)
		assert.Equal(t, []string{"summary", "score", "choice"}, propertyNames(t, got))

		require.NoError(t, llmschema.Validate(schema, []byte(`{"summary": "s", "score": 1, "choice": "c"}`)))
	}
}
