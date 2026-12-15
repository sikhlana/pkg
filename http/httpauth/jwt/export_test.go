package jwt

import "time"

// Timings are the verifiers' waits, which tests shorten.
type Timings struct {
	MinBackoff       time.Duration
	MaxBackoff       time.Duration
	MinInterval      time.Duration
	MaxInterval      time.Duration
	UnknownKeyWindow time.Duration
}

// DefaultTimings exposes the timings outside tests, for tests to shorten some of.
func DefaultTimings() Timings {
	t := defaultTimings()

	return Timings{
		MinBackoff:       t.minBackoff,
		MaxBackoff:       t.maxBackoff,
		MinInterval:      t.minInterval,
		MaxInterval:      t.maxInterval,
		UnknownKeyWindow: t.unknownKeyWindow,
	}
}

// NewWithTimings exposes newVerifiers, for tests.
func NewWithTimings(p Params, t Timings) *Verifiers {
	return newVerifiers(p, timings{
		minBackoff:       t.MinBackoff,
		maxBackoff:       t.MaxBackoff,
		minInterval:      t.MinInterval,
		maxInterval:      t.MaxInterval,
		unknownKeyWindow: t.UnknownKeyWindow,
	})
}
