package protobuf

import (
	"go.uber.org/fx"

	"github.com/sikhlana/pkg/http/httpnegotiation"
)

// Module plugs Codec into httpnegotiation.CodecGroup, for every router and REST client in the app. List it once.
var Module = fx.Module("httpnegotiation/protobuf",
	httpnegotiation.ProvideCodec(func() Codec { return Codec{} }),
)
