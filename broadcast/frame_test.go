package broadcast_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/broadcast"
)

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
