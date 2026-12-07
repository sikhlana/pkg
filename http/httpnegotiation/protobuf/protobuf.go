// Package protobuf plugs protobuf codecs into an fx app's routers and REST clients. List Module once and every router
// binds and answers application/x-protobuf, and JSON for proto messages follows the proto3 JSON mapping, as every REST
// client's does. The codecs themselves are the codec module's, in go.saifmahmud.name/pkg/codec/protobuf.
package protobuf

import "go.saifmahmud.name/pkg/codec/protobuf"

// Codec is the codec module's protobuf.Codec, the binary protobuf codec at order 10. Prefer codec/protobuf's Codec in
// new code.
type Codec = protobuf.Codec
