package redisbroadcast_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"go.saifmahmud.name/pkg/broadcast/framepb"
)

// encodedFrame returns a frame on topic carrying v as JSON, from a sender other than the test's apps.
func encodedFrame(t *testing.T, topic, v string) string {
	t.Helper()

	b, err := proto.Marshal(&framepb.Frame{
		Topic:       topic,
		Origin:      "elsewhere",
		ContentType: "application/json",
		Body:        []byte(`"` + v + `"`),
	})
	require.NoError(t, err)

	return string(b)
}
