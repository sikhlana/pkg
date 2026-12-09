package broadcast_test

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/broadcast/framepb"
)

// frameV011 is a frame with every field set, marshalled deterministically by broadcast 0.1.1.
const frameV011 = "0a0b63616368652e657669637412066f726967696e1a1f6170706c69636174696f6e2f6a736f6e3b20636861727365743d" +
	"7574662d3822460a0b7472616365706172656e74123730302d30616637363531393136636434336464383434386562323131633830" +
	"333139632d623761643662373136393230333333312d3031221a0a0a74726163657374617465120c76656e646f723d76616c7565" +
	"2a0b7b226b6579223a2261227d"

func TestFrameRoundTrip(t *testing.T) {
	t.Parallel()

	for name, f := range map[string]broadcast.FrameFields{
		"every field": {
			Topic:       "cache.evict",
			Origin:      "origin",
			ContentType: "application/json; charset=utf-8",
			Metadata:    map[string]string{"traceparent": "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"},
			Body:        []byte(`{"key":"a"}`),
		},
		"empty metadata and body": {Topic: "cache.evict", Origin: "origin"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := broadcast.RoundTrip(f)

			require.NoError(t, err)
			assert.Equal(t, f.Topic, got.Topic)
			assert.Equal(t, f.Origin, got.Origin)
			assert.Equal(t, f.ContentType, got.ContentType)
			assert.Len(t, got.Metadata, len(f.Metadata))

			for k, v := range f.Metadata {
				assert.Equal(t, v, got.Metadata[k])
			}

			assert.Equal(t, string(f.Body), string(got.Body))
		})
	}
}

// TestFrameRegistersBesideAnotherFrameProto links broadcast's frame beside a fixture registered at frame.proto:
// protobuf-go's registry panics at init when two files share a path, so reaching this test is most of it.
func TestFrameRegistersBesideAnotherFrameProto(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "frame.proto", (&Frame{}).ProtoReflect().Descriptor().ParentFile().Path())
	assert.Equal(t, "saifmahmud/pkg/broadcast/v1/frame.proto",
		(&framepb.Frame{}).ProtoReflect().Descriptor().ParentFile().Path())
}

func TestFrameDecodesEarlierReleases(t *testing.T) {
	t.Parallel()

	raw, err := hex.DecodeString(frameV011)
	require.NoError(t, err)

	got, err := broadcast.Unframe(raw)

	require.NoError(t, err)
	assert.Equal(t, broadcast.FrameFields{
		Topic:       "cache.evict",
		Origin:      "origin",
		ContentType: "application/json; charset=utf-8",
		Metadata: map[string]string{
			"traceparent": "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01",
			"tracestate":  "vendor=value",
		},
		Body: []byte(`{"key":"a"}`),
	}, got)
}
