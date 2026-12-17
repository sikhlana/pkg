package broadcasttest

import (
	"context"
	"slices"
	"sync"
)

// Call is one broadcast a Spy recorded.
type Call struct {
	Topic string
	Value any
}

// Spy is a broadcast.Sender that records every broadcast's topic and value, in order, and fails each with the error
// set by SetError until it's cleared. The zero Spy records and succeeds. It takes any topic, subscribed or not: only
// the real Broadcaster refuses a topic no subscriber in the app subscribes to, with broadcast.ErrUndeclared. It's safe
// for concurrent use. Swap it in for the app's broadcaster with
// fx.Decorate(func(broadcast.Sender) broadcast.Sender { return spy }).
type Spy struct {
	mu    sync.Mutex
	calls []Call
	err   error
}

// Broadcast records topic and v, and returns the error SetError set, if any. A failed broadcast is recorded too.
func (s *Spy) Broadcast(_ context.Context, topic string, v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.calls = append(s.calls, Call{Topic: topic, Value: v})

	return s.err
}

// Calls returns every broadcast recorded so far, in order.
func (s *Spy) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.calls)
}

// SetError makes every later broadcast fail with err. A nil err clears it.
func (s *Spy) SetError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.err = err
}
