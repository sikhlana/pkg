package broadcasttest

import (
	"bytes"
	"context"
	"slices"
	"sync"

	"go.saifmahmud.name/pkg/broadcast"
)

// Hub is an in-memory transport for broadcast frames. Every connector it hands out reaches every other, so apps that
// register its connector act as replicas of one service. It delivers each frame, synchronously, to every open
// subscription on the frame's topic, the sender's own included, so a test exercises the echo the core drops; a frame
// reaches a subscription that's open but not yet serving once it serves. It's safe for concurrent use.
type Hub struct {
	mu   sync.Mutex
	subs []*subscription
}

// connector is a connector on a Hub, and its publish half.
type connector struct {
	hub *Hub
}

// subscription is a connector's subscribe half.
type subscription struct {
	hub     *Hub
	topics  []string
	mu      sync.Mutex
	pending [][]byte
	deliver func(context.Context, []byte)
}

// NewHub returns an empty Hub.
func NewHub() *Hub {
	return &Hub{}
}

// Connector returns a connector on the Hub, for broadcast.ProvideConnector:
//
//	broadcast.ProvideConnector("memory", hub.Connector)
func (h *Hub) Connector() broadcast.Connector {
	return connector{hub: h}
}

// OpenPublisher returns the connector itself.
func (c connector) OpenPublisher(context.Context) (broadcast.Publisher, error) {
	return c, nil
}

// OpenSubscriber joins the Hub for topics.
func (c connector) OpenSubscriber(_ context.Context, topics []string) (broadcast.Subscription, error) {
	s := &subscription{hub: c.hub, topics: slices.Clone(topics)}

	c.hub.mu.Lock()
	c.hub.subs = append(c.hub.subs, s)
	c.hub.mu.Unlock()

	return s, nil
}

// Publish delivers a copy of frame to every subscription on topic before it returns.
func (c connector) Publish(ctx context.Context, topic string, frame []byte) error {
	c.hub.mu.Lock()
	subs := slices.Clone(c.hub.subs)
	c.hub.mu.Unlock()

	for _, s := range subs {
		if slices.Contains(s.topics, topic) {
			s.receive(ctx, bytes.Clone(frame))
		}
	}

	return nil
}

// Close does nothing: the publish half holds nothing.
func (connector) Close(context.Context) error {
	return nil
}

// receive hands frame to the subscription now when it serves, or holds it until it does.
func (s *subscription) receive(ctx context.Context, frame []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.deliver == nil {
		s.pending = append(s.pending, frame)

		return
	}

	s.deliver(ctx, frame)
}

// Serve hands the frames held so far to deliver, then every frame the Hub delivers, until ctx ends.
func (s *subscription) Serve(ctx context.Context, deliver func(context.Context, []byte)) error {
	s.mu.Lock()

	for _, frame := range s.pending {
		deliver(ctx, frame)
	}

	s.pending = nil
	s.deliver = deliver
	s.mu.Unlock()

	<-ctx.Done()

	s.mu.Lock()
	s.deliver = nil
	s.mu.Unlock()

	return nil
}

// Close leaves the Hub.
func (s *subscription) Close(context.Context) error {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()

	s.hub.subs = slices.DeleteFunc(s.hub.subs, func(o *subscription) bool { return o == s })

	return nil
}
