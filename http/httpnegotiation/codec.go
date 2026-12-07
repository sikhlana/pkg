package httpnegotiation

import "go.saifmahmud.name/pkg/codec"

// Codec is codec.Codec: it encodes and decodes the media types it claims, on io.Reader and io.Writer, so the same
// codec serves a router's requests and responses, a REST client's, and any other transport. A codec written against
// either name plugs in through CodecGroup. Prefer codec.Codec in new code.
type Codec = codec.Codec

// OrderedCodec is codec.OrderedCodec: a Codec that declares its place in every chain it joins, lowest first. Prefer
// codec.OrderedCodec in new code.
type OrderedCodec = codec.OrderedCodec

// Ordered returns c at order, replacing any order c declares itself, as codec.Ordered does, so an app can place a
// codec it didn't write. Prefer codec.Ordered in new code.
func Ordered(order int, c Codec) OrderedCodec {
	return codec.Ordered(order, c)
}
