package protobuf

import "errors"

// ErrNotMessage is a value given to a codec's Decode or Encode that isn't a proto.Message. A caller that uses the codec
// codec.Chain.Decoder or codec.Chain.Encoder returned with the same target or value it asked about never sees it,
// since the chain asks CanDecode or CanEncode first. It carries the value's type.
var ErrNotMessage = errors.New("not a protobuf message")
