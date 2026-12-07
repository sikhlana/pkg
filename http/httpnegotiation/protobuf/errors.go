package protobuf

import "go.saifmahmud.name/pkg/codec/protobuf"

// ErrNotMessage is the codec module's protobuf.ErrNotMessage, the same value, so errors.Is matches either name: a
// value given to a codec's Decode or Encode that isn't a proto.Message. It carries the value's type.
var ErrNotMessage = protobuf.ErrNotMessage
