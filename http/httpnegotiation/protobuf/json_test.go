package protobuf_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/typepb"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httpnegotiation/protobuf"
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
