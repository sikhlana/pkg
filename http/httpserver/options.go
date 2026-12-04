package httpserver

import "time"

// Option sets a per-build setting of a Provider.
type Option func(*options)

// options holds the settings a Provider's Options set for one build.
type options struct {
	name              string
	tlsReloadInterval time.Duration
	drainDelay        time.Duration
}

// WithName names the server: every record it logs carries the name as the server attribute, net/http's error reports
// and tlsconfig's key pair records included. An empty name adds nothing.
func WithName(name string) Option {
	return func(o *options) {
		o.name = name
	}
}

// WithTLSReloadInterval sets the least time between checks of the server's TLS key pair and client CA files for
// changes. Zero means tlsconfig's default; a negative interval fails a TLS server's build with
// tlsconfig.ErrNegativeReloadInterval.
func WithTLSReloadInterval(d time.Duration) Option {
	return func(o *options) {
		o.tlsReloadInterval = d
	}
}

// WithDrainDelay sets how long the server keeps accepting connections once its serve context ends, before it drains.
// Zero, the default, drains at once; a negative delay fails the build with ErrNegativeDrainDelay. The shutdown timeout
// starts once the delay has passed, so the two add up.
func WithDrainDelay(d time.Duration) Option {
	return func(o *options) {
		o.drainDelay = d
	}
}
