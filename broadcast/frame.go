package broadcast

import (
	"fmt"

	"google.golang.org/protobuf/proto"

	"go.saifmahmud.name/pkg/broadcast/framepb"
)

// message is a broadcast message as the core handles it, before framing and after unframing.
type message struct {
	topic       string
	origin      string
	contentType string
	metadata    map[string]string
	body        []byte
}

// frame encodes m as a framepb.Frame.
func (m message) frame() ([]byte, error) {
	b, err := proto.Marshal(&framepb.Frame{
		Topic:       m.topic,
		Origin:      m.origin,
		ContentType: m.contentType,
		Metadata:    m.metadata,
		Body:        m.body,
	})
	if err != nil {
		return nil, fmt.Errorf("encoding frame: %w", err)
	}

	return b, nil
}

// unframe decodes b as a framepb.Frame.
func unframe(b []byte) (message, error) {
	var f framepb.Frame

	if err := proto.Unmarshal(b, &f); err != nil {
		return message{}, fmt.Errorf("decoding frame: %w", err)
	}

	return message{
		topic:       f.GetTopic(),
		origin:      f.GetOrigin(),
		contentType: f.GetContentType(),
		metadata:    f.GetMetadata(),
		body:        f.GetBody(),
	}, nil
}
