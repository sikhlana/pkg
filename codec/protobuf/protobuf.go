// Package protobuf holds the protobuf codecs: Codec, the binary encoding at order 10, and JSONCodec, the proto3 JSON
// mapping at order 20, ahead of codec.JSON. Both take proto messages only, so in a chain with codec.JSON a proto
// message is encoded as protobuf and every other value falls through to codec.JSON.
package protobuf

import (
	"fmt"
	"io"

	"google.golang.org/protobuf/proto"
)

// Codec is the binary protobuf codec, at order 10. It decodes application/x-protobuf, application/protobuf and
// application/vnd.google.protobuf, writes application/x-protobuf, and takes proto.Message values only.
type Codec struct{}

// MediaTypes returns application/x-protobuf, application/protobuf and application/vnd.google.protobuf.
func (Codec) MediaTypes() []string {
	return []string{"application/x-protobuf", "application/protobuf", "application/vnd.google.protobuf"}
}

// ContentType returns application/x-protobuf.
func (Codec) ContentType() string {
	return "application/x-protobuf"
}

// Order returns 10, ahead of every JSON codec, so a chain encodes a proto message as binary protobuf.
func (Codec) Order() int {
	return 10
}

// CanDecode reports whether target is a proto.Message.
func (Codec) CanDecode(target any) bool {
	_, ok := target.(proto.Message)

	return ok
}

// CanEncode reports whether v is a proto.Message.
func (Codec) CanEncode(v any) bool {
	_, ok := v.(proto.Message)

	return ok
}

// Decode reads r to the end and merges the message it encodes into target, keeping fields the body doesn't set.
// target must be a proto.Message.
func (Codec) Decode(r io.Reader, target any) error {
	m, ok := target.(proto.Message)

	if !ok {
		return fmt.Errorf("%w: %T", ErrNotMessage, target)
	}

	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}

	return proto.UnmarshalOptions{Merge: true}.Unmarshal(b, m)
}

// Encode writes v's protobuf encoding to w. v must be a proto.Message.
func (Codec) Encode(w io.Writer, v any) error {
	m, ok := v.(proto.Message)

	if !ok {
		return fmt.Errorf("%w: %T", ErrNotMessage, v)
	}

	b, err := proto.Marshal(m)
	if err != nil {
		return err
	}

	_, err = w.Write(b)

	return err
}
