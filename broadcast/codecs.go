package broadcast

import (
	"bytes"
	"fmt"
	"mime"
	"strings"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/codec"
)

// CodecGroup is the fx group tag codecs join the broadcast codec chain through. ProvideCodec registers into it. The
// standard JSON codec is always in the chain; protobuf joins only when the app adds codec/protobuf's codecs.
const CodecGroup = `group:"broadcast:codec"`

// ProvideCodec adds the codec constructor builds from the graph to the broadcast codec chain. constructor can take any
// parameters fx can supply, and returns any type that implements codec.Codec, optionally followed by an error. A
// constructor that returns a nil codec adds nothing.
func ProvideCodec(constructor any) fx.Option {
	return fx.Provide(fx.Annotate(constructor, fx.As(new(codec.Codec)), fx.ResultTags(CodecGroup)))
}

// newChain returns the broadcast codec chain: codecs and the standard JSON codec. It fails as codec.NewChain does, and
// with ErrUnreadableCodec when a codec writes a media type no codec in the chain claims.
func newChain(codecs []codec.Codec) (codec.Chain, error) {
	ch, err := codec.NewChain(append([]codec.Codec{codec.JSON{}}, codecs...)...)
	if err != nil {
		return codec.Chain{}, fmt.Errorf("building codec chain: %w", err)
	}

	for c := range ch.All() {
		ct := c.ContentType()

		if ct == "" {
			continue
		}

		if mt, _, parseErr := mime.ParseMediaType(ct); parseErr != nil || !ch.Claimed(mt) {
			return codec.Chain{}, fmt.Errorf("%w: %T writes %q", ErrUnreadableCodec, codec.Unwrap(c), ct)
		}
	}

	return ch, nil
}

// decode decodes body, encoded as contentType, into target through the first codec in ch that claims its media type
// and can decode into target. A JSON body its codec fails to decode fails with ErrInvalidJSON; a +json codec decides
// its own strictness about what follows the value.
func decode(ch codec.Chain, contentType string, body []byte, target any) error {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return fmt.Errorf("parsing content type %q: %w", contentType, err)
	}

	c, _ := ch.Decoder(mt, target)

	if c == nil {
		return fmt.Errorf("%w: %q into %T", ErrNoDecoder, mt, target)
	}

	err = c.Decode(bytes.NewReader(body), target)

	switch {
	case err == nil:
		return nil
	case mt == "application/json" || strings.HasSuffix(mt, "+json"):
		return fmt.Errorf("%w: decoding %q into %T: %w", ErrInvalidJSON, mt, target, err)
	default:
		return fmt.Errorf("decoding %q into %T: %w", mt, target, err)
	}
}
