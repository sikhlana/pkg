package httpbroadcast

import (
	"errors"
	"time"

	"go.saifmahmud.name/pkg/config/configsize"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httpserver"
)

const (
	// DefaultRetryAttempts is how many times a frame is tried on a peer when PublishConfig.RetryAttempts is zero.
	DefaultRetryAttempts = 3

	// DefaultRetryMaxDelay caps the wait between attempts on a peer when PublishConfig.RetryMaxDelay is zero.
	DefaultRetryMaxDelay = time.Second

	// DefaultBodyLimit is the largest frame the server accepts when [SubscribeConfig.BodyLimit] is zero: 1 MiB.
	DefaultBodyLimit = configsize.MiB
)

// Config is the http backend's section of the app's broadcast config, under the key http. The backend validates
// it when one of its halves opens, reporting each problem under http., so the app's section marks it validate:"-".
type Config struct {
	// Publish configures sending.
	Publish PublishConfig `mapstructure:"publish"`

	// Subscribe configures receiving.
	Subscribe SubscribeConfig `mapstructure:"subscribe"`
}

// Validate returns both halves' problems, and the backend's own, each under its key: a missing publish.service or
// publish.port, a publish.port out of range, a negative retry setting or body_limit, a missing publish.tls.server_name
// with TLS enabled, and a subscribe.port that is unset or differs from publish.port, since every replica dials its
// peers on publish.port and a server listening anywhere else, a random port included, never receives a frame.
func (c Config) Validate() error {
	return errors.Join(append([]error{
		configvalidator.ValidateField(&c, &c.Publish),
		configvalidator.ValidateField(&c, &c.Subscribe),
	}, problems(c)...)...)
}

// problems returns the backend's own problems with c, keyed from the section: the checks no library's validate tag
// or Validate method makes. They're kept out of validate tags, since a failed tag would stop the walk reaching
// Validate and hide the rest.
func problems(c Config) []error {
	var errs []error

	add := func(key string, err error) {
		errs = append(errs, &configvalidator.Error{Key: key, Err: err})
	}

	required := func() error { return &configvalidator.RuleError{Tag: "required"} }
	atLeast := func(n string) error { return &configvalidator.RuleError{Tag: "gte", Param: n} }

	if c.Publish.Service == "" {
		add("publish.service", required())
	}

	switch {
	case c.Publish.Port == 0:
		add("publish.port", required())
	case c.Publish.Port < 1:
		add("publish.port", atLeast("1"))
	case c.Publish.Port > 65535:
		add("publish.port", &configvalidator.RuleError{Tag: "lte", Param: "65535"})
	}

	if c.Publish.RetryAttempts < 0 {
		add("publish.retry_attempts", atLeast("0"))
	}

	if c.Publish.RetryMaxDelay < 0 {
		add("publish.retry_max_delay", atLeast("0"))
	}

	if c.Publish.TLS.Enabled && c.Publish.TLS.ServerName == "" {
		add("publish.tls.server_name", required())
	}

	if c.Subscribe.BodyLimit < 0 {
		add("subscribe.body_limit", atLeast("0"))
	}

	switch {
	case c.Subscribe.Port == 0:
		add("subscribe.port", required())
	case c.Subscribe.Port != c.Publish.Port:
		add("subscribe.port", ErrPortMismatch)
	}

	return errs
}

// PublishConfig configures the publish half: where the peers are, the HTTP client that reaches them, the key it
// sends and how it retries.
type PublishConfig struct {
	// Config is the HTTP client's settings, squashed. With TLS enabled, TLS.ServerName is required: peers are dialled
	// by address, and every peer's certificate is verified against that one name.
	httpclient.Config `mapstructure:",squash"`

	// Service is the DNS name every replica's address resolves from, such as a Kubernetes headless service. It's
	// resolved afresh on every broadcast.
	Service string `mapstructure:"service"`

	// Port is the port every replica's server listens on: its subscribe.port.
	Port int `mapstructure:"port"`

	// PreSharedKeys are the keys this replica may send; the first is sent as a bearer token. Empty sends none, for
	// peers that authenticate by client certificate. Each may be given from a file, and is re-read as it rotates.
	PreSharedKeys []configvalue.String `mapstructure:"pre_shared_keys"`

	// RetryAttempts is how many times a frame is tried on a peer that certainly didn't receive it. Zero means
	// DefaultRetryAttempts.
	RetryAttempts int `mapstructure:"retry_attempts"`

	// RetryMaxDelay caps the jittered, growing wait between attempts. Zero means DefaultRetryMaxDelay.
	RetryMaxDelay time.Duration `mapstructure:"retry_max_delay"`
}

// SubscribeConfig configures the subscribe half: the server frames arrive on, and the keys it accepts.
type SubscribeConfig struct {
	// Config is the server's settings, squashed. With TLS enabled and client certificates required and verified,
	// peers may authenticate by certificate.
	httpserver.Config `mapstructure:",squash"`

	// PreSharedKeys are the keys the server accepts as a bearer token, any of them, so a key rotates by adding the new
	// one here first. Each may be given from a file, and is re-read as it rotates.
	PreSharedKeys []configvalue.String `mapstructure:"pre_shared_keys"`

	// BodyLimit is the largest frame the server accepts, a size such as 1MiB or 1048576. Zero means
	// [DefaultBodyLimit].
	BodyLimit configsize.Bytes `mapstructure:"body_limit"`

	// PeerName is the DNS name a client certificate must carry among its subject alternative names to authenticate,
	// usually the shared name in publish.tls.server_name, so other workloads holding certificates from the same CA
	// can't send frames. Required when peers authenticate by client certificate alone; empty, no certificate
	// authenticates.
	PeerName string `mapstructure:"peer_name"`
}

// retryAttempts returns RetryAttempts, or DefaultRetryAttempts when it's zero.
func (c PublishConfig) retryAttempts() int {
	if c.RetryAttempts == 0 {
		return DefaultRetryAttempts
	}

	return c.RetryAttempts
}

// retryMaxDelay returns RetryMaxDelay, or DefaultRetryMaxDelay when it's zero.
func (c PublishConfig) retryMaxDelay() time.Duration {
	if c.RetryMaxDelay == 0 {
		return DefaultRetryMaxDelay
	}

	return c.RetryMaxDelay
}

// bodyLimit returns BodyLimit, or [DefaultBodyLimit] when it's zero.
func (c SubscribeConfig) bodyLimit() configsize.Bytes {
	if c.BodyLimit == 0 {
		return DefaultBodyLimit
	}

	return c.BodyLimit
}

// section holds Config under its key in broadcast's config, so problems are reported as an operator writes them.
type section struct {
	HTTP Config `mapstructure:"http"`
}

// validate returns every problem with cfg, each under http. A failed validate tag in a library's settings stops the walk
// reaching Config.Validate, so the backend's own problems are added here too, each once, and one report lists them
// all.
func validate(cfg Config) error {
	err := configvalidator.Validate(&section{HTTP: cfg})
	reported := map[string]bool{}

	for _, e := range leaves(err) {
		reported[e.Error()] = true
	}

	errs := []error{err}

	for _, p := range problems(cfg) {
		for _, e := range leaves(p) {
			keyed := &configvalidator.Error{Key: "http." + e.Key, Err: e.Err}

			if !reported[keyed.Error()] {
				errs = append(errs, keyed)
			}
		}
	}

	return errors.Join(errs...)
}

// leaves returns every *configvalidator.Error in err's tree.
func leaves(err error) []*configvalidator.Error {
	if e, ok := err.(*configvalidator.Error); ok { //nolint:errorlint // A leaf is matched exactly; the tree is walked below.
		return []*configvalidator.Error{e}
	}

	var out []*configvalidator.Error

	switch u := err.(type) { //nolint:errorlint // Unwrapping one level at a time is the walk.
	case interface{ Unwrap() []error }:
		for _, child := range u.Unwrap() {
			out = append(out, leaves(child)...)
		}
	case interface{ Unwrap() error }:
		out = append(out, leaves(u.Unwrap())...)
	}

	return out
}
