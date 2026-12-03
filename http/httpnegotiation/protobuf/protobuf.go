// Package protobuf plugs a protobuf codec into an fx app's routers and REST clients. List Module once and every
// router binds and answers application/x-protobuf, and every REST client encodes and decodes it.
package protobuf

import (
	"fmt"
	"io"

	"google.golang.org/protobuf/proto"
)

// Codec is the protobuf codec. It decodes application/x-protobuf, application/protobuf and
// application/vnd.google.protobuf, writes application/x-protobuf, and supports proto.Message values only.
type Codec struct{}

// MediaTypes returns application/x-protobuf, application/protobuf and application/vnd.google.protobuf.
func (Codec) MediaTypes() []string {
	return []string{"application/x-protobuf", "application/protobuf", "application/vnd.google.protobuf"}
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

// Supports reports whether v is a proto.Message.
func (Codec) Supports(v any) bool {
	_, ok := v.(proto.Message)

	return ok
}
