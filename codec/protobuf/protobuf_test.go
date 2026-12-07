package protobuf_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"go.saifmahmud.name/pkg/codec"
	"go.saifmahmud.name/pkg/codec/protobuf"
)

var _ codec.OrderedCodec = protobuf.Codec{}

// encode returns m's protobuf encoding.
func encode(t *testing.T, m proto.Message) []byte {
	t.Helper()

	b, err := proto.Marshal(m)
	require.NoError(t, err)

	return b
}

func TestProtobufDeclares(t *testing.T) {
	c := protobuf.Codec{}

	assert.Equal(t,
		[]string{"application/x-protobuf", "application/protobuf", "application/vnd.google.protobuf"},
		c.MediaTypes(),
	)
	assert.Equal(t, "application/x-protobuf", c.ContentType())
	assert.Equal(t, 10, c.Order())
	assert.True(t, c.CanDecode(&wrapperspb.StringValue{}))
	assert.True(t, c.CanEncode(&wrapperspb.StringValue{}))
	assert.False(t, c.CanDecode(&struct{}{}))
	assert.False(t, c.CanEncode(struct{}{}))
}

func TestProtobufRoundTrip(t *testing.T) {
	var buf bytes.Buffer

	require.NoError(t, protobuf.Codec{}.Encode(&buf, wrapperspb.String("a")))

	var got wrapperspb.StringValue

	require.NoError(t, protobuf.Codec{}.Decode(&buf, &got))
	assert.Equal(t, "a", got.GetValue())
}

func TestProtobufMergesIntoSetFields(t *testing.T) {
	got := &durationpb.Duration{Nanos: 5}

	require.NoError(t, protobuf.Codec{}.Decode(bytes.NewReader(encode(t, &durationpb.Duration{Seconds: 7})), got))
	assert.Equal(t, int64(7), got.GetSeconds())
	assert.Equal(t, int32(5), got.GetNanos())
}

func TestProtobufMalformedBody(t *testing.T) {
	require.Error(t, protobuf.Codec{}.Decode(bytes.NewReader([]byte{0xff}), &wrapperspb.StringValue{}))
}

func TestProtobufNotMessage(t *testing.T) {
	type plain struct{}

	for name, c := range map[string]codec.Codec{"binary": protobuf.Codec{}, "JSON": protobuf.JSONCodec{}} {
		t.Run(name, func(t *testing.T) {
			err := c.Decode(bytes.NewReader(nil), &plain{})

			require.ErrorIs(t, err, protobuf.ErrNotMessage)
			assert.Contains(t, err.Error(), "*protobuf_test.plain")

			err = c.Encode(&bytes.Buffer{}, plain{})

			require.ErrorIs(t, err, protobuf.ErrNotMessage)
			assert.Contains(t, err.Error(), "protobuf_test.plain")
		})
	}
}
