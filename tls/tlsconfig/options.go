package tlsconfig

import "time"

// Option is developer wiring for building a TLS configuration with TLSConfig.
type Option func(*options)

type options struct {
	interval time.Duration
}

// WithReloadInterval sets the least time between checks of key pair and CA files for changes. Zero means
// configvalue.DefaultInterval; a negative interval makes TLSConfig fail with ErrNegativeReloadInterval.
func WithReloadInterval(d time.Duration) Option {
	return func(o *options) {
		o.interval = d
	}
}

// prepare starts both TLSConfig methods: it reports false and no error for a disabled config, and otherwise runs v's
// Validate and builds opts, reporting false with the first failure.
func prepare(enabled bool, v interface{ Validate() error }, opts []Option) (options, bool, error) {
	if !enabled {
		return options{}, false, nil
	}

	if err := v.Validate(); err != nil {
		return options{}, false, err
	}

	o := buildOptions(opts)

	if o.interval < 0 {
		return options{}, false, ErrNegativeReloadInterval
	}

	return o, true, nil
}

func buildOptions(opts []Option) options {
	var o options

	for _, opt := range opts {
		opt(&o)
	}

	return o
}
