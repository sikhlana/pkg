package queue

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"sync"
	"time"

	"go.uber.org/fx"
)

// Memory is an in-memory broker: every backend it hands out sends to and receives from the same queues, so apps
// sharing one Memory act as services on one broker. A send succeeds only while a receiver has the queue open; a send to
// any other queue fails with ErrNoRoute. A queue's messages stay while it has no receiver, for the next one. A retried
// message is queued again once its delay has passed, with its attempt counted; a released one at once, without
// counting; a dead-lettered one is kept, readable through DeadLetters. Deliveries have no lease, since nothing else can
// take a message. Nothing survives the process, and dead letters are kept without bound, so it's for tests, development
// and single-binary tools. The zero Memory is ready to use and safe for concurrent use; it implements Backend itself.
type Memory struct {
	mu     sync.Mutex
	queues map[string]*memQueue
	dead   map[string][]Message
}

// memoryName is the name [ProvideMemory] registers the memory backend under.
const memoryName = "memory"

// ProvideMemory registers the backend memory, which gives each broker on it a [Memory] of its own, for an app that may
// run its queues within the process: a broker's messages reach only the process's own handlers, with the same policy as
// on any other backend. A send succeeds only for a queue the broker's runner receives, so in a single binary the
// receiving side starts before the first send. No backend is registered unless the app lists one. It takes no settings:
// its section, which an app needn't name, is an empty struct.
func ProvideMemory() fx.Option {
	return ProvideBackend(memoryName, func() func(string, struct{}) *Memory {
		return func(string, struct{}) *Memory { return &Memory{} }
	})
}

// memQueue is one of a Memory's queues.
type memQueue struct {
	// receivers counts the queue's open receivers. The Memory's lock guards it.
	receivers int

	mu    sync.Mutex
	items []memItem

	// ready holds a token while items may be waiting, so a Receive blocked on an empty queue wakes.
	ready chan struct{}
}

// memItem is a queued message with the attempt its next delivery is.
type memItem struct {
	msg     Message
	attempt int
}

// memSender is a Memory's send half.
type memSender struct {
	m *Memory
}

// memReceiver is a Memory's receiving half for one queue.
type memReceiver struct {
	m     *Memory
	name  string
	q     *memQueue
	close sync.Once
}

// memDelivery is a delivery from a Memory. msg is the handler's copy of item's message; item stays as it was queued,
// so a retry or a release queues it untouched by the handler.
type memDelivery struct {
	m    *Memory
	name string
	q    *memQueue
	item memItem
	msg  Message
}

// Backend returns m, for a [Producer] or a [Worker] built without fx.
func (m *Memory) Backend() Backend {
	return m
}

// Factory returns what builds a broker's backend on m, for [ProvideBackend] to register: every broker on it, in every
// app that registers it, shares m's queues.
func (m *Memory) Factory() func(name string, section struct{}) Backend {
	return func(string, struct{}) Backend { return m }
}

// DeadLetters returns the messages dead-lettered on the queue name so far, oldest first.
func (m *Memory) DeadLetters(name string) []Message {
	m.mu.Lock()
	defer m.mu.Unlock()

	dead := make([]Message, 0, len(m.dead[name]))

	for _, msg := range m.dead[name] {
		dead = append(dead, msg.clone())
	}

	return dead
}

// OpenSender returns a send half that queues each message on its queue, failing with ErrNoRoute for a queue no
// receiver has open.
func (m *Memory) OpenSender(context.Context) (SendCloser, error) {
	return memSender{m: m}, nil
}

// OpenReceiver opens the queue name, creating it when it's the first receiver ever, and returns a receiving half for
// it. Receivers of one queue share its messages, each delivered to one of them.
func (m *Memory) OpenReceiver(_ context.Context, name string, _ ReceiveOptions) (Receiver, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.queues == nil {
		m.queues = map[string]*memQueue{}
	}

	q := m.queues[name]

	if q == nil {
		q = &memQueue{ready: make(chan struct{}, 1)}
		m.queues[name] = q
	}

	q.receivers++

	return &memReceiver{m: m, name: name, q: q}, nil
}

// queue returns the queue name, or nil when no receiver has it open.
func (m *Memory) queue(name string) *memQueue {
	m.mu.Lock()
	defer m.mu.Unlock()

	if q := m.queues[name]; q != nil && q.receivers > 0 {
		return q
	}

	return nil
}

// deadLetter keeps msg among the queue name's dead letters.
func (m *Memory) deadLetter(name string, msg Message) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.dead == nil {
		m.dead = map[string][]Message{}
	}

	m.dead[name] = append(m.dead[name], msg)
}

// push queues it and wakes a waiting Receive.
func (q *memQueue) push(it memItem) {
	q.mu.Lock()
	q.items = append(q.items, it)
	q.mu.Unlock()

	q.signal()
}

// pop takes the oldest item, reporting false when there's none. It passes the wake-up on while items remain, so
// every waiting Receive gets one.
func (q *memQueue) pop() (memItem, bool) {
	q.mu.Lock()

	if len(q.items) == 0 {
		q.mu.Unlock()

		return memItem{}, false
	}

	it := q.items[0]
	q.items = q.items[1:]
	more := len(q.items) > 0
	q.mu.Unlock()

	if more {
		q.signal()
	}

	return it, true
}

// signal leaves a wake-up token, unless one is already waiting.
func (q *memQueue) signal() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// Send queues a copy of msg on the queue name as its first attempt, or fails with ErrNoRoute when no receiver has it
// open.
func (s memSender) Send(_ context.Context, name string, msg Message) error {
	q := s.m.queue(name)

	if q == nil {
		return fmt.Errorf("%w: %q", ErrNoRoute, name)
	}

	q.push(memItem{msg: msg.clone(), attempt: 1})

	return nil
}

// Close does nothing.
func (memSender) Close(context.Context) error {
	return nil
}

// Receive returns the queue's oldest message, waiting for one until ctx ends.
func (r *memReceiver) Receive(ctx context.Context) (Delivery, error) {
	for {
		if it, ok := r.q.pop(); ok {
			return &memDelivery{m: r.m, name: r.name, q: r.q, item: it, msg: it.msg.clone()}, nil
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-r.q.ready:
		}
	}
}

// Close closes the receiver, once. The queue's messages stay for its other and later receivers, but while it has none,
// sends to it fail with ErrNoRoute.
func (r *memReceiver) Close(context.Context) error {
	r.close.Do(func() {
		r.m.mu.Lock()
		r.q.receivers--
		r.m.mu.Unlock()
	})

	return nil
}

// Message returns the delivered message.
func (d *memDelivery) Message() Message {
	return d.msg
}

// Attempt returns the attempt this delivery is.
func (d *memDelivery) Attempt() int {
	return d.item.attempt
}

// Ack forgets the message.
func (*memDelivery) Ack(context.Context) error {
	return nil
}

// Retry queues the message again once after has passed, as the next attempt.
func (d *memDelivery) Retry(_ context.Context, after time.Duration) error {
	next := memItem{msg: d.item.msg, attempt: d.item.attempt + 1}

	time.AfterFunc(after, func() { d.q.push(next) })

	return nil
}

// Release queues the message again at once, as the same attempt.
func (d *memDelivery) Release(context.Context) error {
	d.q.push(d.item)

	return nil
}

// DeadLetter keeps the message among the queue's dead letters.
func (d *memDelivery) DeadLetter(context.Context, string) error {
	d.m.deadLetter(d.name, d.item.msg)

	return nil
}

// clone returns a copy of m sharing no metadata map or body with it, so what a handler does to one delivery never
// reaches the next, as with a real broker.
func (m Message) clone() Message {
	return Message{
		ID:          m.ID,
		ContentType: m.ContentType,
		Metadata:    maps.Clone(m.Metadata),
		Body:        bytes.Clone(m.Body),
	}
}
