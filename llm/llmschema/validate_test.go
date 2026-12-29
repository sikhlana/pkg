package llmschema_test

import (
	"encoding/json/jsontext"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/llm/llmschema"
)

type report struct {
	Reasoning string    `json:"reasoning"`
	Answer    string    `json:"answer,omitempty" jsonschema:"maxLength=5"`
	At        time.Time `json:"at"`
}

func reflectReport(t *testing.T) any {
	t.Helper()

	s, err := llmschema.Reflect[report]()
	require.NoError(t, err)

	return s
}

func violations(t *testing.T, err error) []llmschema.Violation {
	t.Helper()

	failed, ok := errors.AsType[*llmschema.ValidationError](err)
	require.True(t, ok, "want a *ValidationError, got %v", err)

	return failed.Violations
}

func TestValidatePasses(t *testing.T) {
	s := reflectReport(t)

	require.NoError(
		t,
		llmschema.Validate(s, []byte(`{"reasoning": "r", "answer": "short", "at": "2026-12-12T10:00:00Z"}`)),
	)
	require.NoError(
		t,
		llmschema.Validate(s, []byte(`{"reasoning": "r", "answer": null, "at": "2026-12-12T10:00:00Z"}`)),
	)
}

func TestValidateEnforcesStrippedConstraint(t *testing.T) {
	err := llmschema.Validate(
		reflectReport(t),
		[]byte(`{"reasoning": "r", "answer": "far too long", "at": "2026-12-12T10:00:00Z"}`),
	)

	got := violations(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "/answer", got[0].Pointer)
	assert.Contains(t, got[0].Message, "maxLength")
	assert.NotContains(t, got[0].Message, "null")
}

func TestValidateEnforcesFormat(t *testing.T) {
	err := llmschema.Validate(reflectReport(t), []byte(`{"reasoning": "r", "answer": null, "at": "yesterday"}`))

	got := violations(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "/at", got[0].Pointer)
}

func TestValidateIgnoresUnknownFormats(t *testing.T) {
	schema := jsontext.Value(`{"type": "object", "properties": {"id": {"type": "string", "format": "int64"}},
		"required": ["id"], "additionalProperties": false}`)

	require.NoError(t, llmschema.Validate(schema, []byte(`{"id": "not a number"}`)))
}

func TestValidateReportsEveryViolation(t *testing.T) {
	err := llmschema.Validate(reflectReport(t), []byte(`{"answer": null, "at": "2026-12-12T10:00:00Z", "extra": 1}`))

	got := violations(t, err)
	require.Len(t, got, 2)
	assert.Empty(t, got[0].Pointer)
	assert.Empty(t, got[1].Pointer)
	messages := got[0].Message + "\n" + got[1].Message
	assert.Contains(t, messages, "reasoning")
	assert.Contains(t, messages, "extra")
}

func TestValidateRefusesRepeatedMembers(t *testing.T) {
	schema := jsontext.Value(`{"type": "object", "properties": {"n": {"type": "integer", "minimum": 1}},
		"required": ["n"], "additionalProperties": false}`)

	got := violations(t, llmschema.Validate(schema, []byte(`{"n": 0, "n": 1}`)))
	require.Len(t, got, 1)
	assert.Equal(t, "/n", got[0].Pointer)
	assert.Contains(t, got[0].Message, "duplicate")
}

func TestValidateRefusesNumbersItCantCompare(t *testing.T) {
	limited := `{"type": "number", "minimum": 0, "maximum": 1}`
	unique := `{"type": "array", "items": {"type": "number"}, "uniqueItems": true}`

	for name, tt := range map[string]struct {
		property, value, pointer string
	}{
		"huge":                {limited, `1e9999999`, "/n"},
		"tiny":                {limited, `1e-9999999`, "/n"},
		"negative, upper E":   {limited, `-2.5E+9999999`, "/n"},
		"past an int":         {limited, `1e99999999999999999999`, "/n"},
		"integer":             {`{"type": "integer", "minimum": 0}`, `1e9999999`, "/n"},
		"among unique values": {unique, `[` + strings.Repeat(`0,`, 24) + `1e9999999]`, "/n/24"},
	} {
		t.Run(name, func(t *testing.T) {
			schema := jsontext.Value(`{"type": "object", "properties": {"n": ` + tt.property + `},
				"required": ["n"], "additionalProperties": false}`)

			got := violations(t, llmschema.Validate(schema, []byte(`{"n": `+tt.value+`}`)))
			require.Len(t, got, 1)
			assert.Equal(t, tt.pointer, got[0].Pointer)
			assert.Contains(t, got[0].Message, "exponent")
		})
	}
}

// The validator compares numbers as big.Rats, so Validate refuses the numbers big.Rat does and takes the rest.
func TestValidateTakesEveryNumberBigRatDoes(t *testing.T) {
	for _, number := range []string{
		"0", "-1.5", "1e400", "1E+400", "1e-400",
		"1e1000000", "1e1000001", "1e-1000000", "1e-1000001",
		"0.1e1000001", "0.1e1000002", "0.1e-999999", "0.1e-1000000",
		"0." + strings.Repeat("1", 1_000_000), "0." + strings.Repeat("1", 1_000_001),
	} {
		_, ok := new(big.Rat).SetString(number)
		err := llmschema.Validate(jsontext.Value(`{"type": "number"}`), []byte(number))

		assert.Equal(t, ok, err == nil, "%.20s, %d bytes: %v", number, len(number), err)
	}
}

func TestValidateRefusesNonJSON(t *testing.T) {
	err := llmschema.Validate(reflectReport(t), []byte(`I can't help with that`))

	got := violations(t, err)
	require.Len(t, got, 1)
	assert.Empty(t, got[0].Pointer)
	assert.Contains(t, got[0].Message, "isn't valid JSON")
}

func TestValidateRefusesBrokenSchema(t *testing.T) {
	err := llmschema.Validate(jsontext.Value(`{"type": "banana"}`), []byte(`{}`))
	require.ErrorIs(t, err, llmschema.ErrInvalidSchema)

	_, ok := errors.AsType[*llmschema.ValidationError](err)
	assert.False(t, ok)
}

func TestValidateAcceptsNullForAnOptionalFragmentProperty(t *testing.T) {
	strict, err := llmschema.StrictFragment(jsontext.Value(
		`{"type": "object", "properties": {"a": {"type": "string"}, "b": {"type": "string"}}, "required": ["a"]}`))
	require.NoError(t, err)

	require.NoError(t, llmschema.Validate(strict, []byte(`{"a": "x", "b": null}`)))
}

func TestValidationErrorText(t *testing.T) {
	err := &llmschema.ValidationError{Violations: []llmschema.Violation{
		{Pointer: "", Message: "missing property 'a'"},
		{Pointer: "/b", Message: "got number, want string"},
	}}

	assert.Equal(t, "at \"\": missing property 'a'\nat \"/b\": got number, want string", err.Error())
}

func TestValidateLoadsNoExternalReference(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "defs.json"), []byte(`{"type": "string"}`), 0o600))
	t.Chdir(dir)

	for _, ref := range []string{"defs.json", "file://" + filepath.ToSlash(filepath.Join(dir, "defs.json"))} {
		err := llmschema.Validate(jsontext.Value(`{"$ref": "`+ref+`"}`), []byte(`"x"`))
		require.ErrorIs(t, err, llmschema.ErrInvalidSchema, ref)
	}
}

func TestValidateDropsNullBranchOfOneOf(t *testing.T) {
	schema := jsontext.Value(
		`{"type": "object", "properties": {"s": {"oneOf": [{"type": "string", "maxLength": 3}, {"type": "null"}]}},
		"required": ["s"], "additionalProperties": false}`,
	)

	got := violations(t, llmschema.Validate(schema, []byte(`{"s": "toolong"}`)))
	require.Len(t, got, 1)
	assert.Equal(t, "/s", got[0].Pointer)
	assert.NotContains(t, got[0].Message, "null")
}

func TestValidateReportsViolationsInAStableOrder(t *testing.T) {
	schema := jsontext.Value(`{"type": "object", "properties": {"a": {"type": "integer"}, "b": {"type": "integer"},
		"c": {"type": "integer"}, "d": {"type": "integer"}, "e": {"type": "integer"}, "f": {"type": "integer"}},
		"required": ["a", "b", "c", "d", "e", "f"], "additionalProperties": false}`)
	answer := []byte(`{"a": "1", "b": 2, "c": "3", "d": 4, "x": 1, "y": 2, "z": 3}`)

	seen := map[string]bool{}

	for range 50 {
		seen[llmschema.Validate(schema, answer).Error()] = true
	}

	require.Len(t, seen, 1)

	got := violations(t, llmschema.Validate(schema, answer))
	assert.Equal(t, []llmschema.Violation{
		{Pointer: "", Message: "additional properties 'x' not allowed"},
		{Pointer: "", Message: "additional properties 'y' not allowed"},
		{Pointer: "", Message: "additional properties 'z' not allowed"},
		{Pointer: "", Message: "missing property 'e'"},
		{Pointer: "", Message: "missing property 'f'"},
		{Pointer: "/a", Message: "got string, want integer"},
		{Pointer: "/c", Message: "got string, want integer"},
	}, got)
}
