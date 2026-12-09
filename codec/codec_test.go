package codec_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/codec"
)

func TestOrderedUndeclaredComesFirst(t *testing.T) {
	plugged := claimingCodec{name: "plugged", claims: []string{"application/json"}, contentType: "application/json"}
	ch := newChain(t, codec.JSON{}, plugged)

	assert.Equal(t, "plugged", decodedBy(t, ch, "application/json"))
}

func TestOrderedReordersCodec(t *testing.T) {
	plugged := claimingCodec{name: "plugged", claims: []string{"application/json"}, contentType: "application/json"}
	ch := newChain(t, plugged, codec.Ordered(-1, codec.JSON{}))

	c, ok := ch.Decoder("application/json", &record{})

	assert.True(t, ok)
	assert.Equal(t, codec.Ordered(-1, codec.JSON{}), c)
}

func TestOrderedRewraps(t *testing.T) {
	o := codec.Ordered(7, codec.Ordered(5, codec.JSON{}))

	assert.Equal(t, 7, o.Order())
	assert.Equal(t, codec.Ordered(7, codec.JSON{}), o)
	assert.Equal(t, codec.JSON{}, codec.Unwrap(o))
}

func TestUnwrap(t *testing.T) {
	plain := claimingCodec{name: "plain", claims: []string{"text/plain"}}

	tests := []struct {
		name string
		in   codec.Codec
	}{
		{name: "wrapped", in: codec.Ordered(5, plain)},
		{name: "doubly wrapped", in: codec.Ordered(7, codec.Ordered(5, plain))},
		{name: "unwrapped", in: plain},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, plain, codec.Unwrap(tt.in))
		})
	}
}
