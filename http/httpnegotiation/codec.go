package httpnegotiation

import (
	"io"
	"reflect"
)

// Codec encodes and decodes the media types it claims. It works on io.Reader and io.Writer, so the same codec
// serves a router's requests and responses and a REST client's.
type Codec interface {
	// MediaTypes returns the bare media types the codec claims, such as application/json. The first is the one it
	// writes. A Negotiator fails to build when two codecs claim the same one.
	MediaTypes() []string

	// Decode decodes a body read from r into target.
	Decode(r io.Reader, target any) error

	// Encode encodes v to w.
	Encode(w io.Writer, v any) error

	// Supports reports whether the codec can decode into v, or encode v. A body whose codec doesn't support its
	// target fails with ErrUnsupportedMediaType, and a codec that doesn't support a response value isn't offered
	// for it.
	Supports(v any) bool
}

// isNil reports whether c is nil, or a nil pointer, func, map, slice or channel behind the interface.
func isNil(c Codec) bool {
	if c == nil {
		return true
	}

	rv := reflect.ValueOf(c)

	switch rv.Kind() { //nolint:exhaustive // Only kinds that can be nil are checked; the rest never are.
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan, reflect.Interface:
		return rv.IsNil()
	default:
		return false
	}
}
