package queue_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoregistry"

	broadcastframepb "go.saifmahmud.name/pkg/broadcast/framepb"
	"go.saifmahmud.name/pkg/queue"
	"go.saifmahmud.name/pkg/queue/framepb"
)

func TestFrameRoundTrip(t *testing.T) {
	t.Parallel()

	for name, m := range map[string]queue.Message{
		"every field": {
			ID:          "order-42",
			ContentType: "application/json; charset=utf-8",
			Metadata:    map[string]string{"traceparent": "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"},
			Body:        []byte(`{"id":42}`),
		},
		"empty metadata and body": {ID: "order-42", ContentType: "application/json"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			b, err := queue.MarshalFrame(m)

			require.NoError(t, err)

			got, err := queue.UnmarshalFrame(b)

			require.NoError(t, err)
			assert.Equal(t, m.ID, got.ID)
			assert.Equal(t, m.ContentType, got.ContentType)
			assert.Len(t, got.Metadata, len(m.Metadata))

			for k, v := range m.Metadata {
				assert.Equal(t, v, got.Metadata[k])
			}

			assert.Equal(t, string(m.Body), string(got.Body))
		})
	}
}

func TestUnmarshalFrameRejectsGarbage(t *testing.T) {
	t.Parallel()

	_, err := queue.UnmarshalFrame([]byte{0xff, 0xff})

	require.Error(t, err)
}

func TestFrameDescriptorPath(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "saifmahmud/pkg/queue/v1/frame.proto", framepb.File_saifmahmud_pkg_queue_v1_frame_proto.Path())
}

// TestFrameRegistersBesideBroadcasts links both generated frames into one binary: protobuf-go's registry panics at
// init when two files share a path, so reaching this test is most of it.
func TestFrameRegistersBesideBroadcasts(t *testing.T) {
	t.Parallel()

	queueFrame, err := protoregistry.GlobalFiles.FindDescriptorByName("saifmahmud.pkg.queue.v1.Frame")

	require.NoError(t, err)

	broadcastFrame, err := protoregistry.GlobalFiles.FindDescriptorByName("saifmahmud.pkg.broadcast.v1.Frame")

	require.NoError(t, err)
	assert.NotEqual(t, queueFrame.ParentFile().Path(), broadcastFrame.ParentFile().Path())
	assert.NotNil(t, (&broadcastframepb.Frame{}).ProtoReflect())
}
