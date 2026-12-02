package tlsconfig

import "time"

// Option is developer wiring for building a TLS configuration with TLSConfig.
type Option func(*options)

type options struct {
	interval time.Duration
}

// WithReloadInterval sets the least time between checks of key pair and CA files for changes. Zero means
// configvalue.DefaultInterval, 30 seconds; a negative interval makes TLSConfig fail with ErrNegativeReloadInterval.
func WithReloadInterval(d time.Duration) Option {
	return func(o *options) {
		o.interval = d
	}
}

func buildOptions(opts []Option) options {
	var o options

	for _, opt := range opts {
		opt(&o)
	}

	return o
}
