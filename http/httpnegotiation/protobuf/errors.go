package protobuf

import "errors"

// ErrNotMessage is a value given to a codec's Decode or Encode that isn't a proto.Message, as when a REST client gets
// a protobuf response for a result that isn't one. A Negotiator asks CanDecode or CanEncode first, so it never passes
// one. Carries the value's type.
var ErrNotMessage = errors.New("not a protobuf message")
