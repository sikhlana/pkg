package queue

import "cmp"

// DefaultConcurrency is how many attempts at a queue's messages run at once when neither the queue's entry under
// [Config.Queues] nor [Config.Concurrency] sets it.
const DefaultConcurrency = 1

// Config is queue's operator config: which backend carries messages, and how many attempts at once a process runs,
// which follow the infrastructure the operator runs. An app's queue section embeds it, squashed, beside each
// backend's section, which it marks validate:"-" so a backend the mode doesn't select is never checked. The rest of
// a queue's policy is the developer's: [Settings] and [WithPolicy].
type Config struct {
	// Mode names the backend that carries messages, among those the app registers with [ProvideBackend] or
	// [ProvideLocal]. Unset, it resolves to the only one registered; with several registered it's required.
	Mode string `mapstructure:"mode"`

	// Concurrency is how many attempts at a queue's messages run at once, for every queue its entry in Queues doesn't
	// override. Zero means unset.
	Concurrency int `mapstructure:"concurrency" validate:"gte=0"`

	// Queues overrides Concurrency per queue, by name. A key naming no queue with a handler in the app fails building
	// the app with [ErrUndeclared].
	Queues map[string]Limits `mapstructure:"queues" validate:"dive"`
}

// Limits is the operator's config for one queue, under [Config.Queues]: what follows from the capacity the queue's
// consumers have.
type Limits struct {
	// Concurrency is how many attempts at the queue's messages run at once. Zero means unset: [Config.Concurrency],
	// then [DefaultConcurrency].
	Concurrency int `mapstructure:"concurrency" validate:"gte=0"`
}

// concurrency returns the queue name's concurrency: its entry in Queues, then the global key, then
// DefaultConcurrency.
func (c Config) concurrency(name string) int {
	return cmp.Or(c.Queues[name].Concurrency, c.Concurrency, DefaultConcurrency)
}
