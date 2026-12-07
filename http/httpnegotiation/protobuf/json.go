package protobuf

import "go.saifmahmud.name/pkg/codec/protobuf"

// JSONCodec is the codec module's protobuf.JSONCodec, the proto3 JSON codec for application/json at order 20, ahead
// of httpnegotiation.JSON. Prefer codec/protobuf's JSONCodec in new code.
type JSONCodec = protobuf.JSONCodec
