package protobuf

import (
	"go.uber.org/fx"

	"github.com/sikhlana/pkg/http/httpnegotiation"
)

// Module plugs Codec and JSONCodec into httpnegotiation.CodecGroup, for every router and REST client in the app. List
// it once, beside httpnegotiation.Module.
var Module = fx.Module("httpnegotiation/protobuf",
	httpnegotiation.ProvideCodec(func() Codec { return Codec{} }),
	httpnegotiation.ProvideCodec(func() JSONCodec { return JSONCodec{} }),
)
