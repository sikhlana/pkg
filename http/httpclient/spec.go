package httpclient

import (
	"cmp"
	"errors"
	"time"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/dialer"
)

const (
	// DefaultTimeout bounds a whole exchange, redirects and the response body included, when [Settings.Timeout] is
	// zero.
	DefaultTimeout = 30 * time.Second

	// DefaultDialTimeout bounds opening a connection when [Settings.DialTimeout] is zero.
	DefaultDialTimeout = 30 * time.Second

	// DefaultKeepAlive is the interval between TCP keep-alive probes when [Settings.KeepAlive] is zero.
	DefaultKeepAlive = 30 * time.Second

	// DefaultTLSHandshakeTimeout bounds a TLS handshake when [Settings.TLSHandshakeTimeout] is zero.
	DefaultTLSHandshakeTimeout = 10 * time.Second

	// DefaultIdleConnTimeout bounds how long an idle connection stays in the pool when [Settings.IdleConnTimeout] is
	// zero.
	DefaultIdleConnTimeout = 90 * time.Second
)

// Spec is what a client is built from: the operator's [Config] beside the developer's [Settings]. A [ProvideClient]
// constructor returns one, and the [Provider] takes one.
type Spec struct {
	// Config is the client's operator config, as configloader loads it.
	Config Config

	Settings
}

// Settings is a client's developer settings: its timeouts, connection pool limits and reload interval, which are the
// same in every environment. Each zero means its default, and a zero pool limit keeps net/http's. The [Provider]
// checks them, reporting a negative one under its field path, such as Settings.DialTimeout.
type Settings struct {
	// Timeout bounds a whole exchange, from sending the request to reading the end of the response body, redirects
	// included. Zero means [DefaultTimeout]; it can't be turned off.
	Timeout time.Duration `validate:"gte=0"`

	// DialTimeout bounds opening a connection. Zero means [DefaultDialTimeout].
	DialTimeout time.Duration `validate:"gte=0"`

	// KeepAlive is the interval between TCP keep-alive probes on open connections. Zero means [DefaultKeepAlive]. It
	// means nothing on a client with a dialer, whose connections are the dialer's to keep alive.
	KeepAlive time.Duration `validate:"gte=0"`

	// TLSHandshakeTimeout bounds a TLS handshake. Zero means [DefaultTLSHandshakeTimeout].
	TLSHandshakeTimeout time.Duration `validate:"gte=0"`

	// ResponseHeaderTimeout bounds the wait for a response's headers once the request is written. Zero leaves it
	// bounded by Timeout alone.
	ResponseHeaderTimeout time.Duration `validate:"gte=0"`

	// IdleConnTimeout bounds how long an idle connection stays in the pool. Zero means [DefaultIdleConnTimeout].
	IdleConnTimeout time.Duration `validate:"gte=0"`

	// MaxIdleConns limits the idle connections kept across every host. Zero means net/http's 100.
	MaxIdleConns int `validate:"gte=0"`

	// MaxIdleConnsPerHost limits the idle connections kept per host. Zero means net/http's 2.
	MaxIdleConnsPerHost int `validate:"gte=0"`

	// MaxConnsPerHost limits the connections per host, dialling, active and idle; a request over the limit waits.
	// Zero means no limit.
	MaxConnsPerHost int `validate:"gte=0"`

	// ReloadInterval is the least time between checks of the client's rotating files, its TLS material and its proxy
	// URL alike. Zero means configvalue's default of 30s.
	ReloadInterval time.Duration `validate:"gte=0"`
}

// validate returns the one of dialers s's Config names, or nil when it names none, or every problem with s together, as
// one [configvalidator.Errors]: the Config's under their config keys, as configloader reports them, a dialer that can't
// be had among them, then the Settings' under their field paths, such as Settings.Timeout.
func (s *Spec) validate(dialers *dialer.Dialers) (*dialer.Dialer, error) {
	var (
		errs configvalidator.Errors
		d    *dialer.Dialer
	)

	collect := func(err error) {
		if violations, found := errors.AsType[configvalidator.Errors](err); found {
			errs = append(errs, violations...)
		}
	}

	collect(configvalidator.Validate(&s.Config))

	if s.Config.Dialer != "" {
		var err error

		d, err = dialers.Dialer(s.Config.Dialer)
		if err != nil {
			errs = append(errs, &configvalidator.Error{Key: "dialer", Err: err})
		}
	}

	collect(configvalidator.ValidateField(s, &s.Settings))

	if len(errs) > 0 {
		return nil, errs
	}

	return d, nil
}

func (s Settings) timeout() time.Duration {
	return cmp.Or(s.Timeout, DefaultTimeout)
}

func (s Settings) dialTimeout() time.Duration {
	return cmp.Or(s.DialTimeout, DefaultDialTimeout)
}

func (s Settings) keepAlive() time.Duration {
	return cmp.Or(s.KeepAlive, DefaultKeepAlive)
}

func (s Settings) tlsHandshakeTimeout() time.Duration {
	return cmp.Or(s.TLSHandshakeTimeout, DefaultTLSHandshakeTimeout)
}

func (s Settings) idleConnTimeout() time.Duration {
	return cmp.Or(s.IdleConnTimeout, DefaultIdleConnTimeout)
}
