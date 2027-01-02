package queue

import (
	"fmt"

	"google.golang.org/protobuf/proto"

	"go.saifmahmud.name/pkg/queue/framepb"
)

// MarshalFrame encodes m as a framepb.Frame, for a backend whose broker has no properties of its own to carry the
// message's ID, content type and metadata, or too few.
func (m Message) MarshalFrame() ([]byte, error) {
	b, err := proto.Marshal(&framepb.Frame{
		Id:          m.ID,
		ContentType: m.ContentType,
		Metadata:    m.Metadata,
		Body:        m.Body,
	})
	if err != nil {
		return nil, fmt.Errorf("encoding frame: %w", err)
	}

	return b, nil
}

// UnmarshalFrame decodes b, written by [Message.MarshalFrame], back into the message.
func UnmarshalFrame(b []byte) (Message, error) {
	var f framepb.Frame

	if err := proto.Unmarshal(b, &f); err != nil {
		return Message{}, fmt.Errorf("decoding frame: %w", err)
	}

	return Message{
		ID:          f.GetId(),
		ContentType: f.GetContentType(),
		Metadata:    f.GetMetadata(),
		Body:        f.GetBody(),
	}, nil
}
