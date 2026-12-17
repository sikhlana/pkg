package queue

import (
	"time"

	"go.saifmahmud.name/pkg/codec"
)

// Resolve returns the policy of a handler that asked for own under s, with every field resolved.
func Resolve(s Settings, own Policy) Policy {
	return s.resolve(own)
}

// Concurrency returns the queue name's concurrency under c.
func Concurrency(c Config, name string) int {
	return c.concurrency(name)
}

// NewChain returns the queue codec chain with codecs added.
func NewChain(codecs ...codec.Codec) (codec.Chain, error) {
	return newChain(codecs)
}

// Encode encodes v through ch, returning the content type and the body.
func Encode(ch codec.Chain, v any) (string, []byte, error) {
	return encode(ch, v)
}

// Decode decodes body, encoded as contentType, into target through ch.
func Decode(ch codec.Chain, contentType string, body []byte, target any) error {
	return decode(ch, contentType, body, target)
}

// Outcome is how an attempt is settled, for decide's tests.
type Outcome struct {
	Settlement string
	After      time.Duration
	Dropped    string
	DeadLetter string
}

// Result is an attempt's result, for decide's tests.
type Result struct {
	Err         error
	LeaseLost   bool
	Stopped     bool
	Undecodable bool
}

// Decide returns how an attempt with result r at attempt number attempt of a queue with policy p is settled.
func Decide(p Policy, attempt int, r Result) Outcome {
	o := decide(p, attempt, result{err: r.Err, leaseLost: r.LeaseLost, stopped: r.Stopped, undecodable: r.Undecodable})

	return Outcome{Settlement: o.settlement.String(), After: o.after, Dropped: o.dropped, DeadLetter: o.deadLetter}
}

// SetClock replaces w's clock. Call it before w serves.
func SetClock(w *Worker, now func() time.Time, until func(t time.Time) <-chan time.Time) {
	w.clock = clock{now: now, until: until}
}
