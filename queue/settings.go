package queue

import (
	"cmp"
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// The policy's defaults, each used for a [Policy] field the handler's policy and [Settings] both leave zero.
const (
	// DefaultHandlerTimeout is how long an attempt may run before its context is cancelled.
	DefaultHandlerTimeout = 30 * time.Second

	// DefaultMaxAttempts is how many attempts a message gets before it's dead-lettered or dropped.
	DefaultMaxAttempts = 5

	// DefaultRetryDelay is the backoff before a message's second attempt, doubled for each later one.
	DefaultRetryDelay = time.Second

	// DefaultRetryMaxDelay caps the backoff between attempts.
	DefaultRetryMaxDelay = 5 * time.Minute
)

// OnExhausted is what happens to a message whose last attempt failed. The zero OnExhausted is unset.
type OnExhausted string

// The values of [OnExhausted].
const (
	// OnExhaustedDeadLetter dead-letters the message, the default.
	OnExhaustedDeadLetter OnExhausted = "dead_letter"

	// OnExhaustedDrop acknowledges and discards the message.
	OnExhaustedDrop OnExhausted = "drop"
)

// Policy is how a queue's messages are handled: how long an attempt runs, how many times, how long between tries, and
// what happens once the tries run out. A zero field is unset. [Settings] holds the app's global policy, and
// [WithPolicy] one handler's, which wins field by field. How many attempts run at once is the operator's
// [BrokerConfig.Concurrency].
type Policy struct {
	// HandlerTimeout is how long an attempt may run before its context is cancelled and it's retried. Zero means
	// unset.
	HandlerTimeout time.Duration `validate:"gte=0"`

	// MaxAttempts is how many attempts a message gets. Zero means unset.
	MaxAttempts int `validate:"gte=0"`

	// RetryDelay is the backoff before a message's second attempt, doubled for each later one. Zero means unset.
	RetryDelay time.Duration `validate:"gte=0"`

	// RetryMaxDelay caps the backoff. Zero means unset.
	RetryMaxDelay time.Duration `validate:"gte=0"`

	// OnExhausted is what happens to a message whose last attempt failed. Empty means unset.
	OnExhausted OnExhausted `validate:"omitempty,oneof=dead_letter drop"`
}

// Settings is queue's developer settings: the global [Policy], for every handler whose own policy leaves a field
// unset. Each zero field means its default: [DefaultHandlerTimeout], [DefaultMaxAttempts], [DefaultRetryDelay],
// [DefaultRetryMaxDelay] and [OnExhaustedDeadLetter]. [NewWorker] checks them.
type Settings struct {
	Policy
}

// WithSettings supplies s as the app's [Settings], which every broker's [Worker] is built with.
func WithSettings(s Settings) fx.Option {
	return fxwiring.Settings(wiring, s)
}

// AsSettings annotates v, a [Settings] value for fx.Supply or a constructor returning one first for fx.Provide, to
// provide the app's Settings. It panics on anything else, such as a constructor returning a pointer to Settings.
func AsSettings(v any) any {
	return fxwiring.AsSettings[Settings](wiring, v)
}

// check returns every problem with s's validate tags, each under its field path, such as
// Settings.Policy.MaxAttempts.
func (s Settings) check() error {
	return configvalidator.Validate(&struct{ Settings Settings }{s})
}

// check returns every problem with p's validate tags, each under its field path, such as Policy.MaxAttempts.
func (p Policy) check() error {
	return configvalidator.Validate(&struct{ Policy Policy }{p})
}

// resolve returns the policy of a handler that asked for own, with every field set: each from own, then s's global
// policy, then its default.
func (s Settings) resolve(own Policy) Policy {
	return Policy{
		HandlerTimeout: cmp.Or(own.HandlerTimeout, s.HandlerTimeout, DefaultHandlerTimeout),
		MaxAttempts:    cmp.Or(own.MaxAttempts, s.MaxAttempts, DefaultMaxAttempts),
		RetryDelay:     cmp.Or(own.RetryDelay, s.RetryDelay, DefaultRetryDelay),
		RetryMaxDelay:  cmp.Or(own.RetryMaxDelay, s.RetryMaxDelay, DefaultRetryMaxDelay),
		OnExhausted:    cmp.Or(own.OnExhausted, s.OnExhausted, OnExhaustedDeadLetter),
	}
}
