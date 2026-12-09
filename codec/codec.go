// Package codec encodes and decodes values by media type through ordered chains of codecs, independent of any
// transport. A Codec reads one value from an io.Reader and writes one to an io.Writer, so the same codecs serve HTTP
// bodies, broadcasts and message payloads. A Chain orders codecs, rejects malformed and overlapping claims, and finds
// the codec to decode a media type into a target or to encode a value. JSON is the standard codec; the protobuf
// subpackage holds the binary protobuf and protojson codecs.
package codec

import (
	"io"
	"reflect"
)

// Codec encodes and decodes the media types it claims. It works on io.Reader and io.Writer, so the same codec serves
// any transport. Codecs claiming one media type form a chain, lowest order first, and the first that can take a value
// handles it; an OrderedCodec declares its order, and any other Codec counts as order 0.
type Codec interface {
	// MediaTypes returns the bare media types the codec decodes, each exact (application/json) or a type range
	// (text/*). The first is the one a caller lists when it asks for this codec's encoding. A codec claiming none is
	// left out of a chain.
	MediaTypes() []string

	// ContentType returns the media type the codec writes, parameters included, such as
	// application/json; charset=utf-8. Empty means the codec only decodes, and is never chosen to encode.
	ContentType() string

	// CanDecode reports whether the codec can decode into target. It's asked before the body is read, so a codec
	// that declines leaves the body whole for the next in the chain.
	CanDecode(target any) bool

	// CanEncode reports whether the codec can encode v. A codec that can't isn't chosen for v.
	CanEncode(v any) bool

	// Decode decodes a body read from r into target.
	Decode(r io.Reader, target any) error

	// Encode encodes v to w.
	Encode(w io.Writer, v any) error
}

// OrderedCodec is a Codec that declares its place in every chain it joins. Lower orders come first; a Codec that
// isn't an OrderedCodec counts as order 0.
type OrderedCodec interface {
	Codec
	Order() int
}

// ordered is the OrderedCodec Ordered returns.
type ordered struct {
	Codec

	order int
}

// Order returns the order Ordered was given.
func (o ordered) Order() int {
	return o.order
}

// Ordered returns c at order, replacing any order c declares itself, so an app can place a codec it didn't write.
// Given a codec Ordered returned, it replaces that order rather than nesting it.
func Ordered(order int, c Codec) OrderedCodec {
	if o, ok := c.(ordered); ok {
		c = o.Codec
	}

	return ordered{Codec: c, order: order}
}

// orderOf returns c's declared order, or 0 when it declares none.
func orderOf(c Codec) int {
	if o, ok := c.(OrderedCodec); ok {
		return o.Order()
	}

	return 0
}

// Unwrap returns the codec Ordered wrapped, or c itself when Ordered didn't return it, so a caller can name the codec
// it's reporting on.
func Unwrap(c Codec) Codec {
	if o, ok := c.(ordered); ok {
		return o.Codec
	}

	return c
}

// absent reports whether c stands for no codec: nil, a nil pointer, func, map, slice or channel behind the
// interface, or one of those wrapped by Ordered.
func absent(c Codec) bool {
	c = Unwrap(c)

	if c == nil {
		return true
	}

	rv := reflect.ValueOf(c)

	switch rv.Kind() { //nolint:exhaustive // Only kinds that can be nil are checked; the rest never are.
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return rv.IsNil()
	default:
		return false
	}
}
