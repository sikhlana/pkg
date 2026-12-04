package protobuf

import (
	"encoding/json"
	"fmt"
	"io"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// JSONCodec is the proto3 JSON codec for application/json, on protojson, at order 20: ahead of
// httpnegotiation.JSON, which takes every value it passes on. It writes application/json; charset=utf-8. It decodes
// into a proto.Message that isn't a json.Unmarshaler and encodes one that isn't a json.Marshaler, so a message
// generated with a JSON plugin keeps its own encoding.
type JSONCodec struct{}

// MediaTypes returns application/json.
func (JSONCodec) MediaTypes() []string {
	return []string{"application/json"}
}

// ContentType returns application/json; charset=utf-8.
func (JSONCodec) ContentType() string {
	return "application/json; charset=utf-8"
}

// Order returns 20, after the binary Codec and ahead of httpnegotiation.JSON.
func (JSONCodec) Order() int {
	return 20
}

// CanDecode reports whether target is a proto.Message that isn't a json.Unmarshaler.
func (JSONCodec) CanDecode(target any) bool {
	_, isMessage := target.(proto.Message)
	_, hasMethod := target.(json.Unmarshaler)

	return isMessage && !hasMethod
}

// CanEncode reports whether v is a proto.Message that isn't a json.Marshaler.
func (JSONCodec) CanEncode(v any) bool {
	_, isMessage := v.(proto.Message)
	_, hasMethod := v.(json.Marshaler)

	return isMessage && !hasMethod
}

// Decode reads r to the end and merges the message its proto3 JSON encodes into target, keeping fields the body
// doesn't set and discarding fields the message doesn't define. target must be a proto.Message.
func (JSONCodec) Decode(r io.Reader, target any) error {
	m, ok := target.(proto.Message)

	if !ok {
		return fmt.Errorf("%w: %T", ErrNotMessage, target)
	}

	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}

	// protojson resets the message it decodes into, so it decodes into a fresh one that's merged into target.
	decoded := m.ProtoReflect().New().Interface()

	if err = (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(b, decoded); err != nil {
		return err
	}

	proto.Merge(m, decoded)

	return nil
}

// Encode writes v's proto3 JSON encoding to w. v must be a proto.Message.
func (JSONCodec) Encode(w io.Writer, v any) error {
	m, ok := v.(proto.Message)

	if !ok {
		return fmt.Errorf("%w: %T", ErrNotMessage, v)
	}

	b, err := protojson.Marshal(m)
	if err != nil {
		return err
	}

	_, err = w.Write(b)

	return err
}
