package httpnegotiation

import "go.uber.org/fx"

// CodecGroup is the fx group tag codecs are plugged in through. httprouter and httprestclient collect it, so a codec
// in it reaches every router and REST client in the app. ProvideCodec registers into it.
const CodecGroup = `group:"httpnegotiation:codec"`

// ProvideCodec plugs the codec constructor builds from the graph into CodecGroup. constructor can take any
// parameters fx can supply, and returns any type that implements Codec, optionally followed by an error. A
// constructor that returns a nil Codec plugs in nothing.
func ProvideCodec(constructor any) fx.Option {
	return fx.Provide(fx.Annotate(constructor, fx.As(new(Codec)), fx.ResultTags(CodecGroup)))
}
