package httpnegotiation

import (
	"encoding/json"
	"io"
)

// mediaTypeJSON is the media type the built-in JSON codec claims.
const mediaTypeJSON = "application/json"

// JSON is the built-in codec for application/json, on encoding/json. Every Negotiator has it; plugging it in again
// fails with ErrDuplicateMediaType. It supports any value, and calls a type's json.Marshaler and json.Unmarshaler
// methods, as generated protobuf messages have.
type JSON struct{}

// MediaTypes returns application/json.
func (JSON) MediaTypes() []string {
	return []string{mediaTypeJSON}
}

// Decode decodes one JSON value from r into target, merging into what target already holds.
func (JSON) Decode(r io.Reader, target any) error {
	return json.NewDecoder(r).Decode(target)
}

// Encode writes v to w as JSON, followed by a newline.
func (JSON) Encode(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(v)
}

// Supports reports true for any value.
func (JSON) Supports(any) bool {
	return true
}
