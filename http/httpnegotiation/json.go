package httpnegotiation

import (
	"encoding/json"
	"io"
)

// JSON is the standard codec for application/json, on encoding/json, at order 100. It writes
// application/json; charset=utf-8, takes any value, and calls a type's json.Marshaler and json.Unmarshaler methods,
// as messages generated with a protobuf JSON plugin have. Module plugs it in.
type JSON struct{}

// MediaTypes returns application/json.
func (JSON) MediaTypes() []string {
	return []string{"application/json"}
}

// ContentType returns application/json; charset=utf-8: encoding/json always writes UTF-8.
func (JSON) ContentType() string {
	return "application/json; charset=utf-8"
}

// Order returns 100, after codecs that take some values only, such as protobuf's.
func (JSON) Order() int {
	return 100
}

// CanDecode reports true for any target.
func (JSON) CanDecode(any) bool {
	return true
}

// CanEncode reports true for any value.
func (JSON) CanEncode(any) bool {
	return true
}

// Decode decodes one JSON value from r into target, merging into what target already holds.
func (JSON) Decode(r io.Reader, target any) error {
	return json.NewDecoder(r).Decode(target)
}

// Encode writes v to w as JSON, followed by a newline.
func (JSON) Encode(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(v)
}
