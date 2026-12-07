package codec_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/typepb"

	"go.saifmahmud.name/pkg/codec"
	"go.saifmahmud.name/pkg/codec/protobuf"
)

// withProtobuf returns the standard JSON codec and both protobuf codecs.
func withProtobuf() []codec.Codec {
	return []codec.Codec{codec.JSON{}, protobuf.Codec{}, protobuf.JSONCodec{}}
}

func TestChainRangeClaim(t *testing.T) {
	ch := newChain(t, claimingCodec{name: "text", claims: []string{"text/*"}})

	assert.Equal(t, "text", decodedBy(t, ch, "text/markdown"))
}

func TestChainClaimsLowercasedOnce(t *testing.T) {
	ch := newChain(t, claimingCodec{claims: []string{"Application/JSON", "application/json"}})

	var claims [][]string

	for _, cl := range ch.All() {
		claims = append(claims, cl)
	}

	assert.Equal(t, [][]string{{"application/json"}}, claims)
}

func TestChainInvalidClaim(t *testing.T) {
	for name, claim := range map[string]string{
		"parameters": "application/json; charset=utf-8",
		"any type":   "*/*",
		"no subtype": "json",
		"unparsable": "application/",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := codec.NewChain(codec.JSON{}, claimingCodec{claims: []string{claim}})

			require.ErrorIs(t, err, codec.ErrInvalidMediaType)
			assert.Contains(t, err.Error(), claim)
			assert.Contains(t, err.Error(), "codec_test.claimingCodec")
		})
	}
}

func TestChainEqualOrdersOverlap(t *testing.T) {
	for name, tt := range map[string]struct {
		codecs    []codec.Codec
		mediaType string
		names     []string
	}{
		"same type": {
			codecs: []codec.Codec{
				codec.Ordered(5, codec.JSON{}),
				codec.Ordered(5, protobuf.JSONCodec{}),
			},
			mediaType: "application/json",
			names:     []string{"codec.JSON", "protobuf.JSONCodec", "order 5"},
		},
		"cased": {
			codecs: []codec.Codec{
				codec.JSON{},
				codec.Ordered(100, claimingCodec{claims: []string{"Application/JSON"}}),
			},
			mediaType: "application/json",
			names:     []string{"codec.JSON", "codec_test.claimingCodec"},
		},
		"range and exact": {
			codecs: []codec.Codec{
				codec.Ordered(100, claimingCodec{claims: []string{"text/*"}}),
				codec.Ordered(100, claimingCodec{claims: []string{"text/csv"}, contentType: "text/csv"}),
			},
			mediaType: "text/csv",
			names:     []string{"codec_test.claimingCodec and codec_test.claimingCodec"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := codec.NewChain(tt.codecs...)

			require.ErrorIs(t, err, codec.ErrDuplicateMediaType)
			assert.Contains(t, err.Error(), `"`+tt.mediaType+`"`)

			for _, n := range tt.names {
				assert.Contains(t, err.Error(), n)
			}
		})
	}
}

func TestChainDifferentOrdersShareType(t *testing.T) {
	_, err := codec.NewChain(codec.JSON{}, claimingCodec{claims: []string{"application/json"}})

	require.NoError(t, err)
}

func TestChainOrderIndependentOfArguments(t *testing.T) {
	a := claimingCodec{name: "a", claims: []string{"application/x-b"}, contentType: "application/x-a"}
	b := claimingCodec{name: "b", claims: []string{"application/x-a"}, contentType: "application/x-b"}
	decodeOnly := claimingCodec{name: "c", claims: []string{"application/x-c"}}

	for name, codecs := range map[string][]codec.Codec{
		"given in order": {a, b, decodeOnly},
		"given reversed": {decodeOnly, b, a},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, []codec.Codec{a, b, decodeOnly}, newChain(t, codecs...).Codecs())
		})
	}

	patch := claimingCodec{
		name:        "patch",
		claims:      []string{"application/merge-patch+json"},
		contentType: "application/json",
	}
	problem := claimingCodec{
		name:        "problem",
		claims:      []string{"application/problem+json"},
		contentType: "application/json",
	}

	for name, codecs := range map[string][]codec.Codec{
		"same written type, given in order": {patch, problem},
		"same written type, given reversed": {problem, patch},
	} {
		t.Run(name, func(t *testing.T) {
			ch := newChain(t, codecs...)

			assert.Equal(t, []codec.Codec{patch, problem}, ch.Codecs())

			c, ok := ch.Encoder(struct{}{})

			require.True(t, ok)
			assert.Equal(t, patch, c)
		})
	}
}

func TestChainLeavesOutAbsent(t *testing.T) {
	ch := newChain(t,
		nil,
		(*pointerCodec)(nil),
		codec.Ordered(1, nil),
		codec.Ordered(1, (*pointerCodec)(nil)),
		claimingCodec{},
		codec.JSON{},
	)

	assert.Equal(t, []codec.Codec{codec.JSON{}}, ch.Codecs())
}

func TestChainAll(t *testing.T) {
	text := claimingCodec{claims: []string{"text/*"}}
	ch := newChain(t, text, codec.JSON{})

	var (
		codecs []codec.Codec
		claims [][]string
	)

	for c, cl := range ch.All() {
		codecs = append(codecs, c)
		claims = append(claims, cl)
	}

	assert.Equal(t, []codec.Codec{text, codec.JSON{}}, codecs)
	assert.Equal(t, [][]string{{"text/*"}, {"application/json"}}, claims)

	for range ch.All() {
		break
	}
}

func TestChainClaimed(t *testing.T) {
	ch := newChain(t, codec.JSON{}, claimingCodec{claims: []string{"text/*"}})

	assert.True(t, ch.Claimed("Text/CSV"))
	assert.True(t, ch.Claimed("application/json"))
	assert.False(t, newChain(t, codec.JSON{}).Claimed("application/xml"))
}

func TestChainDecoder(t *testing.T) {
	t.Run("case ignored", func(t *testing.T) {
		c, ok := newChain(t, codec.JSON{}).Decoder("Application/JSON", &struct{}{})

		assert.True(t, ok)
		assert.Equal(t, codec.JSON{}, c)
	})

	t.Run("protojson declines a plain struct", func(t *testing.T) {
		c, ok := newChain(t, codec.JSON{}, protobuf.JSONCodec{}).Decoder("application/json", &struct{}{})

		assert.True(t, ok)
		assert.Equal(t, codec.JSON{}, c)
	})

	t.Run("protojson takes a plain message", func(t *testing.T) {
		c, ok := newChain(t, codec.JSON{}, protobuf.JSONCodec{}).Decoder("application/json", &typepb.Field{})

		assert.True(t, ok)
		assert.Equal(t, protobuf.JSONCodec{}, c)
	})

	t.Run("claimed but declined", func(t *testing.T) {
		c, ok := newChain(t, protobuf.Codec{}).Decoder("application/x-protobuf", &struct{}{})

		assert.True(t, ok)
		assert.Nil(t, c)
	})

	t.Run("unclaimed", func(t *testing.T) {
		c, ok := newChain(t, codec.JSON{}).Decoder("application/xml", &struct{}{})

		assert.False(t, ok)
		assert.Nil(t, c)
	})

	t.Run("exact claim ahead of a later range", func(t *testing.T) {
		ch := newChain(t,
			codec.Ordered(100, claimingCodec{name: "text", claims: []string{"text/*"}}),
			claimingCodec{name: "csv", claims: []string{"text/csv"}},
		)

		assert.Equal(t, "csv", decodedBy(t, ch, "text/csv"))
	})

	t.Run("range claim ahead of a later exact", func(t *testing.T) {
		ch := newChain(t,
			claimingCodec{name: "text", claims: []string{"text/*"}},
			codec.Ordered(100, claimingCodec{name: "csv", claims: []string{"text/csv"}}),
		)

		assert.Equal(t, "text", decodedBy(t, ch, "text/csv"))
	})
}

func TestChainEncoder(t *testing.T) {
	ch := newChain(t, withProtobuf()...)

	t.Run("a proto message", func(t *testing.T) {
		c, ok := ch.Encoder(&typepb.Field{})

		require.True(t, ok)
		assert.Equal(t, protobuf.Codec{}, c)
		assert.Equal(t, "application/x-protobuf", c.ContentType())
	})

	t.Run("a plain struct", func(t *testing.T) {
		c, ok := ch.Encoder(struct{}{})

		require.True(t, ok)
		assert.Equal(t, codec.JSON{}, c)
		assert.Equal(t, "application/json; charset=utf-8", c.ContentType())
	})

	t.Run("a decode-only codec", func(t *testing.T) {
		c, ok := newChain(t, claimingCodec{claims: []string{"text/*"}}).Encoder("a")

		assert.False(t, ok)
		assert.Nil(t, c)
	})
}

func TestChainSupported(t *testing.T) {
	assert.Equal(t, []string{"application/json"}, newChain(t, withProtobuf()...).Supported(&struct{}{}))
	assert.Equal(
		t,
		[]string{
			"application/x-protobuf",
			"application/protobuf",
			"application/vnd.google.protobuf",
			"application/json",
		},
		newChain(t, withProtobuf()...).Supported(&typepb.Field{}),
	)
	assert.Equal(t, []string{}, newChain(t, protobuf.Codec{}).Supported(&struct{}{}))
}

func TestChainZero(t *testing.T) {
	var ch codec.Chain

	assert.Empty(t, ch.Codecs())

	for range ch.All() {
		assert.Fail(t, "the zero Chain yielded a codec")
	}

	assert.False(t, ch.Claimed("application/json"))

	c, ok := ch.Decoder("application/json", &struct{}{})

	assert.False(t, ok)
	assert.Nil(t, c)

	c, ok = ch.Encoder(struct{}{})

	assert.False(t, ok)
	assert.Nil(t, c)
	assert.Equal(t, []string{}, ch.Supported(&struct{}{}))
}
