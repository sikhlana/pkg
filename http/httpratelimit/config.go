package httpratelimit

import (
	"math"
	"time"
)

const (
	// DefaultEvery is the interval a token takes to refill when a limit's Every is zero: 1 second.
	DefaultEvery = time.Second

	// DefaultBurst is a bucket's size when a limit's Burst is zero: 60.
	DefaultBurst = 60
)

// Config is httpratelimit's operator config: the limits. The cache instance the buckets live in is the developer's,
// in [Settings].
type Config struct {
	// Default is the limit of a declared limiter a handler asks for that has no entry in Limiters.
	Default LimitConfig `mapstructure:"default"`

	// Limiters sets each limiter [DeclareLimiter] declares, by its name, matched exactly. Under fx, an entry naming no
	// declared limiter fails startup with [ErrUndeclared].
	Limiters map[string]LimitConfig `mapstructure:"limiters" validate:"dive"`
}

// LimitConfig is one limiter's token bucket.
type LimitConfig struct {
	// Every is the interval one token takes to refill, as x/time/rate's rate.Every. Zero means [DefaultEvery].
	Every time.Duration `mapstructure:"every" validate:"gte=0"`

	// Burst is the bucket's size: how many requests one key may send at once. Zero means [DefaultBurst].
	Burst int `mapstructure:"burst" validate:"gte=0"`
}

// Validate fails with [ErrLimitTooLong] when the resolved burst times every, the time an empty bucket takes to refill,
// doesn't fit a time.Duration.
func (c LimitConfig) Validate() error {
	if int64(c.burst()) > math.MaxInt64/int64(c.every()) {
		return ErrLimitTooLong
	}

	return nil
}

// every returns Every, or [DefaultEvery] when it's zero.
func (c LimitConfig) every() time.Duration {
	if c.Every == 0 {
		return DefaultEvery
	}

	return c.Every
}

// burst returns Burst, or [DefaultBurst] when it's zero.
func (c LimitConfig) burst() int {
	if c.Burst == 0 {
		return DefaultBurst
	}

	return c.Burst
}
