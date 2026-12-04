package protobuf_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/typepb"

	"github.com/sikhlana/pkg/http/httpnegotiation"
	"github.com/sikhlana/pkg/http/httpnegotiation/protobuf"
)

var _ httpnegotiation.OrderedCodec = protobuf.JSONCodec{}

// field returns a generated message without JSON methods, with a snake_case field and an enum at its second value.
func field() *typepb.Field {
	return &typepb.Field{Name: "Get", TypeUrl: "t1", Kind: typepb.Field_TYPE_DOUBLE}
}

// fieldJSON is field's proto3 JSON encoding.
const fieldJSON = `{"name":"Get","typeUrl":"t1","kind":"TYPE_DOUBLE"}`

// selfJSON is a proto message with its own JSON methods, as one generated with a JSON plugin is. Its JSON holds only
// the name, under own.
type selfJSON struct {
	*typepb.Field
}

func (m *selfJSON) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]string{"own": m.GetName()})
}

func (m *selfJSON) UnmarshalJSON(b []byte) error {
	var v map[string]string

	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}

	m.Name = v["own"]

	return nil
}

func TestJSONCodecDeclares(t *testing.T) {
	c := protobuf.JSONCodec{}

	assert.Equal(t, []string{"application/json"}, c.MediaTypes())
	assert.Equal(t, "application/json; charset=utf-8", c.ContentType())
	assert.Equal(t, 20, c.Order())
	assert.True(t, c.CanDecode(field()))
	assert.True(t, c.CanEncode(field()))
	assert.False(t, c.CanDecode(&selfJSON{Field: field()}))
	assert.False(t, c.CanEncode(&selfJSON{Field: field()}))
	assert.False(t, c.CanDecode(&struct{}{}))
	assert.False(t, c.CanEncode(map[string]string{}))
}

func TestJSONCodecMapping(t *testing.T) {
	rec, err := respond(t, newNegotiator(t, all()...), "application/json", field())

	require.NoError(t, err)
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.JSONEq(t, fieldJSON, rec.Body.String())
}

func TestJSONCodecOwnMethods(t *testing.T) {
	rec, err := respond(t, newNegotiator(t, all()...), "application/json", &selfJSON{Field: field()})

	require.NoError(t, err)
	assert.JSONEq(t, `{"own":"Get"}`, rec.Body.String())
}

func TestJSONCodecUnknownFields(t *testing.T) {
	var got typepb.Field

	_, err := newNegotiator(t, all()...).Bind(
		newRequest(t, "application/json", []byte(`{"name":"Get","addedLater":true}`)),
		&got,
	)

	require.NoError(t, err)
	assert.Equal(t, "Get", got.GetName())
}

func TestJSONCodecMerges(t *testing.T) {
	got := &typepb.Field{TypeUrl: "kept"}

	_, err := newNegotiator(t, all()...).Bind(newRequest(t, "application/json", []byte(`{"name":"Get"}`)), got)

	require.NoError(t, err)
	assert.Equal(t, "Get", got.GetName())
	assert.Equal(t, "kept", got.GetTypeUrl())
}

func TestJSONCodecMalformedBody(t *testing.T) {
	_, err := newNegotiator(t, all()...).Bind(
		newRequest(t, "application/json", []byte(`{"name":`)),
		&typepb.Field{},
	)

	require.ErrorIs(t, err, httpnegotiation.ErrMalformedBody)
}

func TestJSONCodecRoundTrip(t *testing.T) {
	var buf bytes.Buffer

	require.NoError(t, protobuf.JSONCodec{}.Encode(&buf, field()))

	var got typepb.Field

	require.NoError(t, protobuf.JSONCodec{}.Decode(&buf, &got))
	assert.True(t, proto.Equal(field(), &got))
}
