package httpclient

import "time"

// Option sets a per-build setting of a Provider.
type Option func(*options)

// options holds the settings a Provider's Options set for one build.
type options struct {
	name           string
	reloadInterval time.Duration
}

// buildOptions applies opts in order, skipping a nil Option.
func buildOptions(opts []Option) options {
	var o options

	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}

	return o
}

// WithName names the client: every record it logs carries the name as the client attribute, tlsconfig's and the proxy
// URL's included. An empty name adds nothing.
func WithName(name string) Option {
	return func(o *options) {
		o.name = name
	}
}

// WithReloadInterval sets the least time between checks of the client's rotating files, its TLS material and its proxy
// URL alike. Zero means configvalue's default of 30s; a negative interval fails the build of a client with TLS enabled
// or a proxy URL set.
func WithReloadInterval(d time.Duration) Option {
	return func(o *options) {
		o.reloadInterval = d
	}
}
