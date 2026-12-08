package queue

import (
	"cmp"
	"time"
)

// The policy's defaults, each used for a Policy field left zero by the queue's entry under Config.Queues and by the
// global policy.
const (
	// DefaultHandlerTimeout is how long an attempt may run before its context is cancelled.
	DefaultHandlerTimeout = 30 * time.Second

	// DefaultConcurrency is how many attempts at a queue's messages run at once.
	DefaultConcurrency = 1

	// DefaultMaxAttempts is how many attempts a message gets before it's dead-lettered or dropped.
	DefaultMaxAttempts = 5

	// DefaultRetryDelay is the backoff before a message's second attempt, doubled for each later one.
	DefaultRetryDelay = time.Second

	// DefaultRetryMaxDelay caps the backoff between attempts.
	DefaultRetryMaxDelay = 5 * time.Minute
)

// The values of Policy.OnExhausted.
const (
	onExhaustedDeadLetter = "dead_letter"
	onExhaustedDrop       = "drop"
)

// Config is queue's operator config. An app's queue section embeds it, squashed, beside each connector's section,
// which it marks validate:"-" so a connector the mode doesn't select is never checked.
type Config struct {
	// Mode names the connector that carries messages. It has no default, so a config that forgets it fails startup
	// rather than sending into memory.
	Mode string `mapstructure:"mode" validate:"required"`

	// Policy is the global policy, for every queue its entry in Queues doesn't override.
	Policy `mapstructure:",squash"`

	// Queues overrides the global policy per queue, by name. A key naming no queue with a handler fails starting the
	// worker's runner.
	Queues map[string]Policy `mapstructure:"queues" validate:"dive"`
}

// Policy is how a queue's messages are handled: how long and how many at once, how many times, how long between
// tries, and what happens once the tries run out. A zero field is unset.
type Policy struct {
	// HandlerTimeout is how long an attempt may run before its context is cancelled and it's retried. Zero means
	// unset: a queue's handler timeout resolves from its entry, then the handler's own WithTimeout, then the global
	// key, then DefaultHandlerTimeout.
	HandlerTimeout time.Duration `mapstructure:"handler_timeout" validate:"gte=0"`

	// Concurrency is how many attempts at the queue's messages run at once. Zero means unset.
	Concurrency int `mapstructure:"concurrency" validate:"gte=0"`

	// MaxAttempts is how many attempts a message gets. Zero means unset.
	MaxAttempts int `mapstructure:"max_attempts" validate:"gte=0"`

	// RetryDelay is the backoff before a message's second attempt, doubled for each later one. Zero means unset.
	RetryDelay time.Duration `mapstructure:"retry_delay" validate:"gte=0"`

	// RetryMaxDelay caps the backoff. Zero means unset.
	RetryMaxDelay time.Duration `mapstructure:"retry_max_delay" validate:"gte=0"`

	// OnExhausted is what happens to a message whose last attempt failed: dead_letter or drop. Empty means unset.
	OnExhausted string `mapstructure:"on_exhausted" validate:"omitempty,oneof=dead_letter drop"`
}

// resolve returns the policy of the queue name, whose handler asked for timeout (zero for none), with every field set:
// each from the queue's entry in Queues, then the global policy, then its default, and the handler timeout from the
// handler's own timeout between the queue's entry and the global key.
func (c Config) resolve(name string, timeout time.Duration) Policy {
	q := c.Queues[name]

	return Policy{
		HandlerTimeout: cmp.Or(q.HandlerTimeout, timeout, c.HandlerTimeout, DefaultHandlerTimeout),
		Concurrency:    cmp.Or(q.Concurrency, c.Concurrency, DefaultConcurrency),
		MaxAttempts:    cmp.Or(q.MaxAttempts, c.MaxAttempts, DefaultMaxAttempts),
		RetryDelay:     cmp.Or(q.RetryDelay, c.RetryDelay, DefaultRetryDelay),
		RetryMaxDelay:  cmp.Or(q.RetryMaxDelay, c.RetryMaxDelay, DefaultRetryMaxDelay),
		OnExhausted:    cmp.Or(q.OnExhausted, c.OnExhausted, onExhaustedDeadLetter),
	}
}
