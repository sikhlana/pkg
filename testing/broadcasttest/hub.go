package broadcasttest

import (
	"bytes"
	"context"
	"slices"
	"sync"

	"go.saifmahmud.name/pkg/broadcast"
)

// Hub is an in-memory transport for broadcast frames. Every backend it hands out reaches every other, so apps that
// register its backend act as replicas of one service. It delivers each frame, synchronously, to every open
// subscription on the frame's topic, the sender's own included, so a test exercises the echo the core drops; a frame
// reaches a subscription that's open but not yet serving once it serves. It's safe for concurrent use.
type Hub struct {
	mu   sync.Mutex
	subs []*subscription
}

// backend is a backend on a Hub, and its publish half.
type backend struct {
	hub *Hub
}

// subscription is a backend's subscribe half.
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

// Backend returns a backend on the Hub, for broadcast.ProvideBackend:
//
//	broadcast.ProvideBackend("memory", hub.Backend)
func (h *Hub) Backend() broadcast.Backend {
	return backend{hub: h}
}

// OpenPublisher returns the backend itself.
func (b backend) OpenPublisher(context.Context) (broadcast.Publisher, error) {
	return b, nil
}

// OpenSubscriber joins the Hub for topics.
func (b backend) OpenSubscriber(_ context.Context, topics []string) (broadcast.Subscription, error) {
	s := &subscription{hub: b.hub, topics: slices.Clone(topics)}

	b.hub.mu.Lock()
	b.hub.subs = append(b.hub.subs, s)
	b.hub.mu.Unlock()

	return s, nil
}

// Publish delivers a copy of frame to every subscription on topic before it returns.
func (b backend) Publish(ctx context.Context, topic string, frame []byte) error {
	b.hub.mu.Lock()
	subs := slices.Clone(b.hub.subs)
	b.hub.mu.Unlock()

	for _, s := range subs {
		if slices.Contains(s.topics, topic) {
			s.receive(ctx, bytes.Clone(frame))
		}
	}

	return nil
}

// Close does nothing: the publish half holds nothing.
func (backend) Close(context.Context) error {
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
