package queue_test

import (
	"encoding/json"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/typepb"

	"go.saifmahmud.name/pkg/queue"
)

// order is the plain struct tests send.
type order struct {
	ID int `json:"id"`
}

// acme is a JSON codec for application/vnd.acme+json, writing what it claims unless writes is set.
type acme struct {
	writes string
}

// MediaTypes returns application/vnd.acme+json.
func (acme) MediaTypes() []string {
	return []string{"application/vnd.acme+json"}
}

// ContentType returns what the codec writes.
func (a acme) ContentType() string {
	if a.writes != "" {
		return a.writes
	}

	return "application/vnd.acme+json"
}

// CanDecode reports true.
func (acme) CanDecode(any) bool {
	return true
}

// CanEncode reports false, so it never encodes ahead of JSON.
func (acme) CanEncode(any) bool {
	return false
}

// Decode decodes JSON.
func (acme) Decode(r io.Reader, target any) error {
	return json.NewDecoder(r).Decode(target)
}

// Encode encodes JSON.
func (acme) Encode(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(v)
}

func TestCodecsJSONIntoAProtoMessage(t *testing.T) {
	t.Parallel()

	ch, err := queue.NewChain()

	require.NoError(t, err)

	var got typepb.Type

	require.NoError(t, queue.Decode(ch, "application/json", []byte(`{"name":"orders","sourceContext":{}}`), &got))
	assert.Equal(t, "orders", got.GetName())
	assert.NotNil(t, got.GetSourceContext(), "decoded through protojson, which reads camelCase field names")
}

func TestCodecsJSONIntoAStruct(t *testing.T) {
	t.Parallel()

	ch, err := queue.NewChain()

	require.NoError(t, err)

	var got order

	require.NoError(t, queue.Decode(ch, "application/json; charset=utf-8", []byte(`{"id":42}`), &got))
	assert.Equal(t, order{ID: 42}, got)
}

func TestCodecsBinaryProtobuf(t *testing.T) {
	t.Parallel()

	ch, err := queue.NewChain()

	require.NoError(t, err)

	body, err := proto.Marshal(&typepb.Type{Name: "orders"})

	require.NoError(t, err)

	var got typepb.Type

	require.NoError(t, queue.Decode(ch, "application/x-protobuf", body, &got))
	assert.Equal(t, "orders", got.GetName())
}

func TestCodecsEncodeAProtoMessageAsBinaryAndAStructAsJSON(t *testing.T) {
	t.Parallel()

	ch, err := queue.NewChain()

	require.NoError(t, err)

	ct, body, err := queue.Encode(ch, &typepb.Type{Name: "orders"})

	require.NoError(t, err)
	assert.Equal(t, "application/x-protobuf", ct)

	var msg typepb.Type

	require.NoError(t, proto.Unmarshal(body, &msg))
	assert.Equal(t, "orders", msg.GetName())

	ct, body, err = queue.Encode(ch, order{ID: 42})

	require.NoError(t, err)
	assert.Contains(t, ct, "application/json")
	assert.JSONEq(t, `{"id":42}`, string(body))
}

func TestCodecsTrailingData(t *testing.T) {
	t.Parallel()

	ch, err := queue.NewChain()

	require.NoError(t, err)

	var got order

	require.ErrorIs(t, queue.Decode(ch, "application/json", []byte(`{"id":1}{"id":2}`), &got), queue.ErrInvalidJSON)
	require.ErrorIs(t, queue.Decode(ch, "application/vnd.acme+json", []byte(`{"id":1} 2`), &got), queue.ErrNoDecoder,
		"no codec claims the media type without acme")
}

func TestCodecsPlusJSONTrailingData(t *testing.T) {
	t.Parallel()

	ch, err := queue.NewChain(acme{})

	require.NoError(t, err)

	var got order

	require.ErrorIs(t, queue.Decode(ch, "application/vnd.acme+json", []byte(`{"id":1} 2`), &got), queue.ErrInvalidJSON)
	require.NoError(t, queue.Decode(ch, "application/vnd.acme+json", []byte(`{"id":1}`), &got))
	assert.Equal(t, order{ID: 1}, got)
}

func TestCodecsNoDecoder(t *testing.T) {
	t.Parallel()

	ch, err := queue.NewChain()

	require.NoError(t, err)

	var got order

	require.ErrorIs(t, queue.Decode(ch, "application/x-protobuf", []byte{1}, &got), queue.ErrNoDecoder,
		"binary protobuf into a struct")
	require.ErrorIs(t, queue.Decode(ch, "not a media type", []byte{1}, &got), queue.ErrNoDecoder)
}

func TestCodecsUnclaimedType(t *testing.T) {
	t.Parallel()

	_, err := queue.NewChain(acme{writes: "application/vnd.other+json"})

	require.ErrorIs(t, err, queue.ErrUnreadableCodec)
}
