package queuetest

import (
	"context"
	"slices"
	"sync"

	"go.saifmahmud.name/pkg/queue"
)

// Call is one send a Spy recorded.
type Call struct {
	Queue string
	Value any
}

// Spy is a queue.Sender that records every send's queue and value, in order, and fails each with the error set by
// SetError until it's cleared. The zero Spy records and succeeds. It takes any queue name, declared or not: only the
// real Producer refuses an undeclared queue with queue.ErrUndeclared. It's safe for concurrent use. Swap it in for the
// app's producer with fx.Decorate(func() queue.Sender { return spy }), which never builds the real Producer, so the
// configured backend never opens.
type Spy struct {
	mu    sync.Mutex
	calls []Call
	err   error
}

// Send records name and v, and returns the error SetError set, if any. A failed send is recorded too. Send options
// are ignored.
func (s *Spy) Send(_ context.Context, name string, v any, _ ...queue.SendOption) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.calls = append(s.calls, Call{Queue: name, Value: v})

	return s.err
}

// Calls returns every send recorded so far, in order.
func (s *Spy) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.calls)
}

// SetError makes every later send fail with err. A nil err clears it.
func (s *Spy) SetError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.err = err
}
