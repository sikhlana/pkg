package protobuf_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"

	"go.saifmahmud.name/pkg/llm/llmschema"
	"go.saifmahmud.name/pkg/llm/llmschema/protobuf"
)

const oneofNote = "Set at most one of email and phone, and leave the other null."

func TestFromProtoPresenceDecidesNullability(t *testing.T) {
	s, err := protobuf.FromProto((&Answer{}).ProtoReflect().Descriptor(), nil)
	require.NoError(t, err)

	assert.JSONEq(t, `{
		"type": "object",
		"properties": {
			"mood": {"type": "string", "enum": ["MOOD_HAPPY", "MOOD_SAD"]},
			"note": {"anyOf": [{"type": "string"}, {"type": "null"}]},
			"title": {"type": "string"},
			"email": {"anyOf": [{"type": "string", "description": "`+oneofNote+`"}, {"type": "null"}]},
			"phone": {"anyOf": [{"type": "string", "description": "Set at most one of email and phone, and leave the other null."},
				{"type": "null"}]},
			"summary": {"type": "string", "maxLength": 80},
			"count": {"type": "string", "format": "int64"},
			"at": {"anyOf": [{"type": "string", "format": "date-time"}, {"type": "null"}]}
		},
		"required": ["mood", "note", "title", "email", "phone", "summary", "count", "at"],
		"additionalProperties": false
	}`, marshal(t, s))
}

func TestFromProtoCommentsBecomeDescriptions(t *testing.T) {
	s, err := protobuf.FromProto((&Answer{}).ProtoReflect().Descriptor(), comments(t))
	require.NoError(t, err)

	assert.Equal(t, "The mood the text shows.", s.Properties.Value("mood").Description)
}

func TestFromProtoRefusesOpenObjects(t *testing.T) {
	_, err := protobuf.FromProto((&Labelled{}).ProtoReflect().Descriptor(), nil)
	require.ErrorIs(t, err, llmschema.ErrOpenObject)
	assert.Contains(t, err.Error(), `"/properties/labels"`)

	_, err = protobuf.FromProto((&Tree{}).ProtoReflect().Descriptor(), nil)
	require.ErrorIs(t, err, llmschema.ErrOpenObject)
}

func TestFromProtoWireDropsUnsupportedFormats(t *testing.T) {
	s, err := protobuf.FromProto((&Answer{}).ProtoReflect().Descriptor(), nil)
	require.NoError(t, err)

	for _, provider := range []string{llmschema.OpenAI, llmschema.Anthropic} {
		wire, wireErr := llmschema.Wire(provider, s)
		require.NoError(t, wireErr)

		assert.NotContains(t, string(wire), `"format":"int64"`, provider)
		assert.Contains(t, string(wire), `"format":"date-time"`, provider)
	}
}

func TestFromProtoAnswersDecodeThroughProtojson(t *testing.T) {
	s, err := protobuf.FromProto((&Answer{}).ProtoReflect().Descriptor(), nil)
	require.NoError(t, err)

	answer := []byte(`{"mood": "MOOD_SAD", "note": null, "title": "T", "email": "a@b.c", "phone": null,
		"summary": "S", "count": "7", "at": null}`)
	require.NoError(t, llmschema.Validate(s, answer))

	var decoded Answer
	require.NoError(t, protojson.Unmarshal(answer, &decoded))
	assert.Equal(t, "a@b.c", decoded.GetEmail())
	assert.Nil(t, decoded.Note)

	// Oneof exclusivity isn't in the schema: two members pass Validate and fail decoding.
	both := []byte(`{"mood": "MOOD_SAD", "note": null, "title": "T", "email": "a@b.c", "phone": "1",
		"summary": "S", "count": "7", "at": null}`)
	require.NoError(t, llmschema.Validate(s, both))
	require.Error(t, protojson.Unmarshal(both, &decoded))
}

func TestFromProtoProto2RequiredIsNotNullable(t *testing.T) {
	s, err := protobuf.FromProto((&Legacy{}).ProtoReflect().Descriptor(), nil)
	require.NoError(t, err)

	assert.JSONEq(t, `{
		"type": "object",
		"properties": {
			"name": {"type": "string"},
			"nick": {"anyOf": [{"type": "string"}, {"type": "null"}]}
		},
		"required": ["name", "nick"],
		"additionalProperties": false
	}`, marshal(t, s))

	require.Error(t, llmschema.Validate(s, []byte(`{"name": null, "nick": null}`)))
}

func TestFromProtoDescribesOneofsBySize(t *testing.T) {
	s, err := protobuf.FromProto((&Choices{}).ProtoReflect().Descriptor(), nil)
	require.NoError(t, err)

	assert.JSONEq(t, `{"anyOf": [{"type": "string"}, {"type": "null"}]}`, marshal(t, s.Properties.Value("only")))
	assert.JSONEq(
		t,
		`{"anyOf": [{"type": "string", "description": "Set at most one of first, second and third, and leave the others null."},
		{"type": "null"}]}`,
		marshal(t, s.Properties.Value("second")),
	)
}
