package httpbroadcast

import (
	"errors"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httpserver"
)

// Config is the http backend's section of the app's broadcast config, under the key http. The backend validates
// it when one of its halves opens, reporting each problem under http., so the app's section marks it validate:"-".
// Its retries and frame size limit are the developer's [Settings], and its client's and server's timeouts and
// connection limits are httpclient's and httpserver's defaults.
type Config struct {
	// Publish configures sending.
	Publish PublishConfig `mapstructure:"publish"`

	// Subscribe configures receiving.
	Subscribe SubscribeConfig `mapstructure:"subscribe"`
}

// Validate returns the problems with both halves' operator config, and the backend's own, each under its key: a missing
// publish.service or publish.port, a publish.port out of range, a missing publish.tls.server_name with TLS enabled, and
// a subscribe.port that is unset or differs from publish.port, since every replica dials its peers on publish.port and
// a server listening anywhere else, a random port included, never receives a frame.
func (c Config) Validate() error {
	return errors.Join(append([]error{
		configvalidator.ValidateField(&c, &c.Publish),
		configvalidator.ValidateField(&c, &c.Subscribe),
	}, c.problems()...)...)
}

// problems returns the backend's own problems with c, keyed from the section: the checks no library's validate tag
// or Validate method makes. They're kept out of validate tags, since a failed tag would stop the walk reaching
// Validate and hide the rest.
func (c Config) problems() []error {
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

	if c.Publish.TLS.Enabled && c.Publish.TLS.ServerName == "" {
		add("publish.tls.server_name", required())
	}

	switch {
	case c.Subscribe.Port == 0:
		add("subscribe.port", required())
	case c.Subscribe.Port != c.Publish.Port:
		add("subscribe.port", ErrPortMismatch)
	}

	return errs
}

// PublishConfig configures the publish half: where the peers are, the HTTP client that reaches them and the key it
// sends. How it retries is the developer's [PublishSettings].
type PublishConfig struct {
	// Config is the HTTP client's operator config, squashed. With TLS enabled, TLS.ServerName is required: peers are
	// dialled by address, and every peer's certificate is verified against that one name.
	httpclient.Config `mapstructure:",squash"`

	// Service is the DNS name every replica's address resolves from, such as a Kubernetes headless service. It's
	// resolved afresh on every broadcast.
	Service string `mapstructure:"service"`

	// Port is the port every replica's server listens on: its subscribe.port.
	Port int `mapstructure:"port"`

	// PreSharedKeys are the keys this replica may send; the first is sent as a bearer token. Empty sends none, for
	// peers that authenticate by client certificate. Each may be given from a file, and is re-read as it rotates.
	PreSharedKeys []configvalue.String `mapstructure:"pre_shared_keys"`
}

// SubscribeConfig configures the subscribe half: the server frames arrive on, and the keys it accepts. The largest
// frame it accepts is the developer's [SubscribeSettings].
type SubscribeConfig struct {
	// Config is the server's operator config, squashed. With TLS enabled and client certificates required and verified,
	// peers may authenticate by certificate.
	httpserver.Config `mapstructure:",squash"`

	// PreSharedKeys are the keys the server accepts as a bearer token, any of them, so a key rotates by adding the new
	// one here first. Each may be given from a file, and is re-read as it rotates.
	PreSharedKeys []configvalue.String `mapstructure:"pre_shared_keys"`

	// PeerName is the DNS name a client certificate must carry among its subject alternative names to authenticate,
	// usually the shared name in publish.tls.server_name, so other workloads holding certificates from the same CA
	// can't send frames. Required when peers authenticate by client certificate alone; empty, no certificate
	// authenticates.
	PeerName string `mapstructure:"peer_name"`
}

// section holds Config under its key in broadcast's config, so problems are reported as an operator writes them.
type section struct {
	HTTP Config `mapstructure:"http"`
}

// validateSection returns every problem with c, each under http. A failed validate tag in a library's config stops
// the walk reaching Config.Validate, so the backend's own problems are added here too, each once, and one report lists
// them all.
func (c Config) validateSection() error {
	err := configvalidator.Validate(&section{HTTP: c})
	reported := map[string]bool{}

	for _, e := range leaves(err) {
		reported[e.Error()] = true
	}

	errs := []error{err}

	for _, p := range c.problems() {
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
