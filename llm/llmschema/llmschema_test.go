package llmschema_test

import (
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/netip"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/invopop/jsonschema"
	orderedmap "github.com/pb33f/ordered-map/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/llm/llmschema"
)

type item struct {
	Name string `json:"name"`
}

type answer struct {
	Reasoning string    `json:"reasoning"`
	Summary   string    `json:"summary"        jsonschema:"maxLength=80,description=Short summary."`
	Note      string    `json:"note,omitempty"`
	Pointer   *string   `json:"pointer"`
	When      time.Time `json:"when"`
	Items     []item    `json:"items"`
	Skipped   string    `json:"-"`
}

func TestReflectIsStrict(t *testing.T) {
	s, err := llmschema.Reflect[answer]()
	require.NoError(t, err)

	assert.JSONEq(t, `{
		"type": "object",
		"properties": {
			"reasoning": {"type": "string"},
			"summary": {"type": "string", "maxLength": 80, "description": "Short summary."},
			"note": {"anyOf": [{"type": "string"}, {"type": "null"}]},
			"pointer": {"type": "string"},
			"when": {"type": "string", "format": "date-time"},
			"items": {
				"type": "array",
				"items": {
					"type": "object",
					"properties": {"name": {"type": "string"}},
					"required": ["name"],
					"additionalProperties": false
				}
			}
		},
		"required": ["reasoning", "summary", "note", "pointer", "when", "items"],
		"additionalProperties": false
	}`, marshal(t, s))
}

func TestReflectKeepsPropertyOrder(t *testing.T) {
	s, err := llmschema.Reflect[answer]()
	require.NoError(t, err)

	assert.Equal(t, []string{"reasoning", "summary", "note", "pointer", "when", "items"}, names(s))
}

type arrayWithoutItems []string

func (arrayWithoutItems) JSONSchema() *jsonschema.Schema {
	return &jsonschema.Schema{Type: "array"}
}

func TestReflectRefusesOpenObjects(t *testing.T) {
	tests := []struct {
		name    string
		reflect func() error
		pointer string
	}{
		{"map", reflectErr[struct {
			Labels map[string]string `json:"labels"`
		}], `"/properties/labels"`},
		{"int-keyed map", reflectErr[struct {
			ByID map[int]item `json:"byId"`
		}], `"/properties/byId"`},
		{"any", reflectErr[struct {
			Extra any `json:"extra" jsonschema:"description=Anything."`
		}], `"/properties/extra"`},
		{"array of any", reflectErr[struct {
			List []any `json:"list"`
		}], `"/properties/list/items"`},
		{"array without items", reflectErr[struct {
			List arrayWithoutItems `json:"list"`
		}], `"/properties/list"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.reflect()
			require.ErrorIs(t, err, llmschema.ErrOpenObject)
			assert.Contains(t, err.Error(), tt.pointer)
		})
	}
}

type node struct {
	Value    string `json:"value"`
	Children []node `json:"children"`
}

type left struct {
	Right *right `json:"right"`
}

type right struct {
	Left *left `json:"left"`
}

type ignoredCycle struct {
	Name   string        `json:"name"`
	Parent *ignoredCycle `json:"-"`
}

func TestReflectRefusesRecursiveTypes(t *testing.T) {
	_, err := llmschema.Reflect[node]()
	require.ErrorIs(t, err, llmschema.ErrRecursiveType)
	assert.Contains(t, err.Error(), "llmschema_test.node")

	_, err = llmschema.Reflect[left]()
	require.ErrorIs(t, err, llmschema.ErrRecursiveType)
	assert.Contains(t, err.Error(), "llmschema_test.left")

	_, err = llmschema.Reflect[ignoredCycle]()
	require.NoError(t, err)
}

type tree map[string]tree

type nest []nest

type grid [2][]grid

type rows []cells

type cells map[string]rows

type labels []string

func TestReflectRefusesTypesThatContainThemselves(t *testing.T) {
	tests := []struct {
		name    string
		reflect func() error
		typ     string
	}{
		{"map", reflectErr[struct {
			Tree tree `json:"tree"`
		}], "llmschema_test.tree"},
		{"slice", reflectErr[struct {
			Nest nest `json:"nest"`
		}], "llmschema_test.nest"},
		{"array", reflectErr[struct {
			Grid grid `json:"grid"`
		}], "llmschema_test.grid"},
		{"slice and map", reflectErr[struct {
			Rows rows `json:"rows"`
		}], "llmschema_test.rows"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.reflect()
			require.ErrorIs(t, err, llmschema.ErrRecursiveType)
			assert.Contains(t, err.Error(), tt.typ)
		})
	}
}

func TestReflectAllowsANamedSliceUsedTwice(t *testing.T) {
	require.NoError(t, reflectErr[struct {
		Added   labels `json:"added"`
		Removed labels `json:"removed"`
	}]())
}

type aliasedNode struct {
	Value string `json:"value"`
}

type nodeAlias struct {
	Children []aliasedNode `json:"children"`
}

func (aliasedNode) JSONSchemaAlias() any {
	return nodeAlias{}
}

func TestReflectFollowsSchemaAliases(t *testing.T) {
	_, err := llmschema.Reflect[aliasedNode]()
	require.ErrorIs(t, err, llmschema.ErrRecursiveType)
}

type money struct {
	Amount string `json:"amount"`
}

// moneySchema is shared on purpose: Reflect must not modify a schema a type's JSONSchema returns.
var moneySchema = &jsonschema.Schema{
	Type:       "object",
	Properties: newProperties("amount", &jsonschema.Schema{Type: "string"}),
}

func (money) JSONSchema() *jsonschema.Schema {
	return moneySchema
}

type order struct {
	Price money `json:"price"`
	Tax   money `json:"tax"`
}

func TestReflectLeavesProvidedSchemasAlone(t *testing.T) {
	before := marshal(t, moneySchema)

	var (
		wg      sync.WaitGroup
		schemas [2]*jsonschema.Schema
		errs    [2]error
	)

	for i := range schemas {
		wg.Go(func() {
			schemas[i], errs[i] = llmschema.Reflect[order]()

			if errs[i] == nil {
				errs[i] = llmschema.SetEnum(schemas[i], []string{"1"}, "price", "amount")
			}
		})
	}

	wg.Wait()

	for i, s := range schemas {
		require.NoError(t, errs[i])
		assert.Nil(t, s.Properties.Value("tax").Properties.Value("amount").Enum)
	}

	assert.Equal(t, before, marshal(t, moneySchema))
}

type note struct {
	Text string `json:"text"`
}

// noteSchema has spare capacity in Examples on purpose: invopop appends a field's example tag to it.
var noteSchema = &jsonschema.Schema{
	Type:       "object",
	Properties: newProperties("text", &jsonschema.Schema{Type: "string"}),
	Examples:   append(make([]any, 0, 4), "a", "b", "c"),
	Extras:     map[string]any{"x-tags": append(make([]string, 0, 4), "a", "b")},
}

func (note) JSONSchema() *jsonschema.Schema {
	return noteSchema
}

type annotated struct {
	First  note `json:"first"  jsonschema:"example=x" jsonschema_extras:"x-tags=c"`
	Second note `json:"second" jsonschema:"example=y" jsonschema_extras:"x-tags=d"`
}

func TestReflectLeavesProvidedSliceCapacityAlone(t *testing.T) {
	before := marshal(t, noteSchema)

	var (
		wg   sync.WaitGroup
		errs [2]error
	)

	for i := range errs {
		wg.Go(func() {
			_, errs[i] = llmschema.Reflect[annotated]()
		})
	}

	wg.Wait()

	for _, err := range errs {
		require.NoError(t, err)
	}

	assert.Equal(t, before, marshal(t, noteSchema))
	assert.Len(t, noteSchema.Examples, 3)
}

type amount struct {
	Value int `json:"value"`
}

func (amount) JSONSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type:        "object",
		Properties:  newProperties("amount", &jsonschema.Schema{Ref: "#/$defs/Amount"}),
		Definitions: jsonschema.Definitions{"Amount": {Type: "integer"}},
	}
}

type invoice struct {
	Total amount `json:"total"`
}

func TestReflectRefusesReferences(t *testing.T) {
	_, err := llmschema.Reflect[amount]()
	require.ErrorIs(t, err, llmschema.ErrUnsupportedKeyword)
	assert.Contains(t, err.Error(), `"/properties/amount/$ref"`)

	_, err = llmschema.Reflect[invoice]()
	require.ErrorIs(t, err, llmschema.ErrUnsupportedKeyword)
	assert.Contains(t, err.Error(), `"/properties/total/$defs"`)
}

func TestReflectMakesOmitzeroNullable(t *testing.T) {
	type zero struct {
		Z string `json:"z,omitzero"`
	}

	s, err := llmschema.Reflect[zero]()
	require.NoError(t, err)

	assert.JSONEq(t, `{"type": "object", "properties": {"z": {"anyOf": [{"type": "string"}, {"type": "null"}]}},
		"required": ["z"], "additionalProperties": false}`, marshal(t, s))
}

type kidsNode struct {
	Value string `json:"value"`
	Kids  []any  `json:"kids"`
}

func (kidsNode) JSONSchemaProperty(prop string) any {
	if prop == "kids" {
		return []kidsNode{}
	}

	return nil
}

type inlineOuter struct {
	Name  string      `json:"name"`
	inner inlineInner `json:",inline"` //nolint:govet,staticcheck // invopop inlines an unexported field tagged inline: the case under test
}

type inlineInner struct {
	Back []inlineOuter `json:"back"`
}

func TestReflectFollowsPropertyAliasesAndInlineFields(t *testing.T) {
	_, err := llmschema.Reflect[kidsNode]()
	require.ErrorIs(t, err, llmschema.ErrRecursiveType)

	_, err = llmschema.Reflect[inlineOuter]()
	require.ErrorIs(t, err, llmschema.ErrRecursiveType)

	_ = inlineOuter{}.inner
}

type vendorMap struct {
	Labels string `json:"labels"`
}

func (vendorMap) JSONSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type:                 "object",
		AdditionalProperties: &jsonschema.Schema{Type: "string"},
		Extras:               map[string]any{"x-vendor": jsontext.Value(`1`)},
	}
}

func TestReflectChecksSchemasWithRawExtras(t *testing.T) {
	_, err := llmschema.Reflect[vendorMap]()
	require.ErrorIs(t, err, llmschema.ErrOpenObject)
}

func TestReflectKeepsRequiredTaggedFieldsNonNull(t *testing.T) {
	type tagged struct {
		R string `json:"r,omitempty" jsonschema:"required"`
	}

	s, err := llmschema.Reflect[tagged]()
	require.NoError(t, err)

	assert.JSONEq(t, `{"type": "string"}`, marshal(t, s.Properties.Value("r")))
}

type textID [4]byte

func (id textID) MarshalText() ([]byte, error) {
	return []byte(hex.EncodeToString(id[:])), nil
}

type jsonAmount struct {
	Cents int
}

func (a jsonAmount) MarshalJSON() ([]byte, error) {
	return []byte(strconv.Itoa(a.Cents)), nil
}

func TestReflectReadsTextMarshalersAsStrings(t *testing.T) {
	type addressed struct {
		Addr netip.Addr `json:"addr"`
		ID   textID     `json:"id"`
	}

	s, err := llmschema.Reflect[addressed]()
	require.NoError(t, err)

	assert.JSONEq(t, `{"type": "string"}`, marshal(t, s.Properties.Value("addr")))
	assert.JSONEq(t, `{"type": "string"}`, marshal(t, s.Properties.Value("id")))

	raw, err := json.Marshal(addressed{Addr: netip.MustParseAddr("10.0.0.1")})
	require.NoError(t, err)
	require.NoError(t, llmschema.Validate(s, raw))
}

// levels is shared by every schema textLevel extends, with room for an append to write into.
var levels = append(make([]any, 0, 4), "low", "high")

// textLevel is an int written as text that names its values through JSONSchemaExtend.
type textLevel int

func (l textLevel) MarshalText() ([]byte, error) {
	return []byte(levels[l].(string)), nil
}

func (textLevel) JSONSchemaExtend(s *jsonschema.Schema) {
	s.Enum = levels
}

func TestReflectExtendsTextMarshalers(t *testing.T) {
	type alert struct {
		Level    textLevel   `json:"level"`
		Previous textLevel   `json:"previous,omitempty"`
		History  []textLevel `json:"history"`
		Wider    textLevel   `json:"wider"              jsonschema:"enum=none"`
	}

	s, err := llmschema.Reflect[alert]()
	require.NoError(t, err)

	want := `{"type": "string", "enum": ["low", "high"]}`

	assert.JSONEq(t, want, marshal(t, s.Properties.Value("level")))
	assert.JSONEq(t, `{"anyOf": [`+want+`, {"type": "null"}]}`, marshal(t, s.Properties.Value("previous")))
	assert.JSONEq(t, `{"type": "array", "items": `+want+`}`, marshal(t, s.Properties.Value("history")))
	assert.JSONEq(
		t,
		`{"type": "string", "enum": ["low", "high", "none"]}`,
		marshal(t, s.Properties.Value("wider")),
	)
	assert.Equal(t, []any{"low", "high", nil, nil}, levels[:4], "a field's own enum leaves the shared list alone")
}

func TestReflectRefusesJSONMarshalers(t *testing.T) {
	type priced struct {
		Amount jsonAmount `json:"amount"`
	}

	_, err := llmschema.Reflect[priced]()
	require.ErrorIs(t, err, llmschema.ErrCustomMarshaler)
	assert.Contains(t, err.Error(), "llmschema_test.jsonAmount")
}

func newProperties(name string, s *jsonschema.Schema) *orderedmap.OrderedMap[string, *jsonschema.Schema] {
	p := jsonschema.NewProperties()
	p.Set(name, s)

	return p
}

func TestReflectAllowsRepeatedTypesSideBySide(t *testing.T) {
	type pair struct {
		Start time.Time `json:"start"`
		End   time.Time `json:"end"`
		First item      `json:"first"`
		Last  item      `json:"last"`
	}

	s, err := llmschema.Reflect[pair]()
	require.NoError(t, err)

	assert.Equal(t, []string{"start", "end", "first", "last"}, names(s))
}

func TestReflectKeepsDeclaredConstraints(t *testing.T) {
	type constrained struct {
		Summary string `json:"summary" jsonschema:"maxLength=80,minLength=2,pattern=^[A-Z]"`
		Count   int    `json:"count"   jsonschema:"minimum=1,maximum=9"`
		Email   string `json:"email"   jsonschema:"format=email"`
	}

	s, err := llmschema.Reflect[constrained]()
	require.NoError(t, err)

	assert.JSONEq(t, `{"type": "string", "maxLength": 80, "minLength": 2, "pattern": "^[A-Z]"}`,
		marshal(t, s.Properties.Value("summary")))
	assert.JSONEq(t, `{"type": "integer", "minimum": 1, "maximum": 9}`, marshal(t, s.Properties.Value("count")))
	assert.JSONEq(t, `{"type": "string", "format": "email"}`, marshal(t, s.Properties.Value("email")))
}

func TestReflectReturnsIndependentSchemas(t *testing.T) {
	first, err := llmschema.Reflect[answer]()
	require.NoError(t, err)

	second, err := llmschema.Reflect[answer]()
	require.NoError(t, err)

	first.Properties.Value("reasoning").Enum = []any{"a"}

	assert.Nil(t, second.Properties.Value("reasoning").Enum)
}

func reflectErr[T any]() error {
	_, err := llmschema.Reflect[T]()

	return err
}

func marshal(t *testing.T, v any) string {
	t.Helper()

	raw, err := json.Marshal(v, json.Deterministic(true))
	require.NoError(t, err)

	return string(raw)
}

func names(s *jsonschema.Schema) []string {
	var out []string

	for pair := s.Properties.Oldest(); pair != nil; pair = pair.Next() {
		out = append(out, pair.Key)
	}

	return out
}
