package codec_test

import (
	"encoding/json"
	"io"
	"testing"

	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/codec"
)

// message is a type with its own JSON methods, as a message generated with a protobuf JSON plugin has.
type message struct {
	Name string
}

func (m *message) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]string{"messageName": m.Name})
}

func (m *message) UnmarshalJSON(b []byte) error {
	var v map[string]string

	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}

	m.Name = v["messageName"]

	return nil
}

// claimingCodec claims the given media types, writes contentType, and takes anything. Decoding records name in a
// *record target without reading the body; encoding writes name. It declares no order.
type claimingCodec struct {
	name        string
	claims      []string
	contentType string
}

func (c claimingCodec) MediaTypes() []string {
	return c.claims
}

func (c claimingCodec) ContentType() string {
	return c.contentType
}

func (claimingCodec) CanDecode(any) bool {
	return true
}

func (claimingCodec) CanEncode(any) bool {
	return true
}

func (c claimingCodec) Decode(_ io.Reader, target any) error {
	if r, ok := target.(*record); ok {
		r.By = c.name
	}

	return nil
}

func (c claimingCodec) Encode(w io.Writer, _ any) error {
	_, err := io.WriteString(w, c.name)

	return err
}

// pointerCodec is a codec implemented on a pointer, for a nil pointer behind the interface.
type pointerCodec struct {
	claimingCodec
}

// record is a target recording which claimingCodec decoded into it.
type record struct {
	By string `json:"by"`
}

// newChain builds a Chain from codecs, failing the test on an error.
func newChain(t *testing.T, codecs ...codec.Codec) codec.Chain {
	t.Helper()

	ch, err := codec.NewChain(codecs...)
	require.NoError(t, err)

	return ch
}

// decodedBy returns the name of the claimingCodec ch picks to decode mediaType into a *record, or "" when it picks
// another codec or none.
func decodedBy(t *testing.T, ch codec.Chain, mediaType string) string {
	t.Helper()

	var got record

	c, ok := ch.Decoder(mediaType, &got)
	require.True(t, ok)
	require.NotNil(t, c)
	require.NoError(t, c.Decode(nil, &got))

	return got.By
}
