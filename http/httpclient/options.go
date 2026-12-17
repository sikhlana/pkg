package httpclient

// Option sets a per-build setting of a Provider.
type Option func(*options)

// options holds the settings a Provider's Options set for one build.
type options struct {
	name string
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
