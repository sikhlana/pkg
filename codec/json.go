package codec

import (
	"encoding/json"
	"fmt"
	"io"
)

// JSON is the standard codec for application/json, on encoding/json, at order 100. It writes
// application/json; charset=utf-8, takes any value, and calls a type's json.Marshaler and json.Unmarshaler methods,
// as messages generated with a protobuf JSON plugin have.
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

// Decode decodes one JSON value from r into target, merging into what target already holds. It then reads r to its
// end, so it blocks on a body kept open after a complete value until the body ends or its reader fails. It fails with
// ErrTrailingData at the first byte after the value that isn't JSON whitespace, and returns any error r gives after
// the value unchanged.
func (JSON) Decode(r io.Reader, target any) error {
	dec := json.NewDecoder(r)

	if err := dec.Decode(target); err != nil {
		return err
	}

	return onlyWhitespace(io.MultiReader(dec.Buffered(), r), dec.InputOffset())
}

// onlyWhitespace reads r to its end, failing with ErrTrailingData at the first byte that isn't JSON whitespace, given
// that r starts at offset in the body. It stops at that byte rather than reading or decoding the rest.
func onlyWhitespace(r io.Reader, offset int64) error {
	var buf [64]byte

	for {
		n, err := r.Read(buf[:])

		for _, b := range buf[:n] {
			switch b {
			case ' ', '\t', '\r', '\n':
				offset++
			default:
				return fmt.Errorf("%w at offset %d", ErrTrailingData, offset)
			}
		}

		if err == io.EOF { // A wrapped EOF is the reader's own error, not the body's end.
			return nil
		}

		if err != nil {
			return err
		}
	}
}

// Encode writes v to w as JSON, followed by a newline.
func (JSON) Encode(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(v)
}
