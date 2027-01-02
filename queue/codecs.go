package queue

import (
	"bytes"
	"fmt"
	"mime"
	"strings"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/codec"
	"go.saifmahmud.name/pkg/codec/protobuf"
)

// CodecGroup is the fx group tag codecs join the queue codec chain through. ProvideCodec registers into it. The chain
// always holds the binary protobuf, protojson and standard JSON codecs.
const CodecGroup = `group:"queue:codec"`

// ProvideCodec adds the codec constructor builds from the graph to the queue codec chain. constructor can take any
// parameters fx can supply, and returns any type that implements [codec.Codec], optionally followed by an error. It
// runs only in a command that asks for [*Brokers] or for a broker's worker or runner. A constructor that returns a nil
// codec adds nothing.
func ProvideCodec(constructor any) fx.Option {
	return fx.Provide(fx.Annotate(constructor, fx.As(new(codec.Codec)), fx.ResultTags(CodecGroup)))
}

// newChain returns the queue codec chain: codecs, the binary protobuf and protojson codecs and the standard JSON
// codec, so a proto message is sent as binary protobuf, any other value as JSON, and a JSON body decodes into a proto
// message through protojson and into anything else through encoding/json. It fails as codec.NewChain does, and with
// ErrUnreadableCodec when a codec writes a media type no codec in the chain claims.
func newChain(codecs []codec.Codec) (codec.Chain, error) {
	ch, err := codec.NewChain(append([]codec.Codec{protobuf.Codec{}, protobuf.JSONCodec{}, codec.JSON{}}, codecs...)...)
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

// encode encodes v through the first codec in ch that can encode it, returning the content type it wrote and the
// body. It fails with ErrEncodeFailed when the codec can't encode v.
func encode(ch codec.Chain, v any) (string, []byte, error) {
	c, _ := ch.Encoder(v)

	var body bytes.Buffer

	if err := c.Encode(&body, v); err != nil {
		return "", nil, fmt.Errorf("%w: %T: %w", ErrEncodeFailed, v, err)
	}

	return c.ContentType(), body.Bytes(), nil
}

// decode decodes body, encoded as contentType, into target through the first codec in ch that claims its media type
// and can decode into target. A JSON body its codec fails to decode fails with ErrInvalidJSON; a +json codec decides
// its own strictness about what follows the value.
func decode(ch codec.Chain, contentType string, body []byte, target any) error {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return fmt.Errorf("%w: parsing content type %q: %w", ErrNoDecoder, contentType, err)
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
