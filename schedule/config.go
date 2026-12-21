package schedule

import "cmp"

// DefaultConcurrency is how many runs each replica has in progress at once when [Config.Concurrency] is zero.
const DefaultConcurrency = 100

// Config is schedule's operator config.
type Config struct {
	// Concurrency caps how many runs each replica has in progress at once, so many entries due together, such as
	// every tenant at midnight, don't all hit the lock store and the app's stores at once. A tick beyond it waits for a
	// slot, and one still waiting at its following tick is skipped as late. Zero means [DefaultConcurrency].
	Concurrency int `mapstructure:"concurrency" validate:"gte=0"`
}

// concurrency returns the cap on runs in progress at once.
func (c Config) concurrency() int {
	return cmp.Or(c.Concurrency, DefaultConcurrency)
}
