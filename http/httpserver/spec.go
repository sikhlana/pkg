package httpserver

import (
	"cmp"
	"net/http"
	"time"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

const (
	// DefaultReadTimeout bounds reading a whole request, body included, when [Settings.ReadTimeout] is zero.
	DefaultReadTimeout = 5 * time.Second

	// DefaultReadHeaderTimeout bounds reading a request's headers when [Settings.ReadHeaderTimeout] is zero.
	DefaultReadHeaderTimeout = 5 * time.Second

	// DefaultWriteTimeout bounds writing a response when [Settings.WriteTimeout] is zero.
	DefaultWriteTimeout = 10 * time.Second

	// DefaultIdleTimeout bounds the wait for a keep-alive connection's next request when [Settings.IdleTimeout] is
	// zero.
	DefaultIdleTimeout = 60 * time.Second
)

// settingsKey prefixes the field path a Settings problem is reported under.
const settingsKey = "Settings."

// Spec is what a server is built from: the operator's [Config], the developer's [Settings] and the handler it serves.
// A [ProvideServer] constructor returns one, and a [Provider] takes one.
type Spec struct {
	// Config is the operator's settings, validated where they're loaded and again by the Provider.
	Config Config

	// Settings is the developer's settings, checked by the Provider. Zero fields mean the defaults.
	Settings

	// Handler is what the server serves. A nil handler, or a nil pointer or func behind the interface, fails the build
	// with [ErrNilHandler].
	Handler http.Handler
}

// Settings is a server's developer settings: the same in every environment, so they're code, not operator config.
// Each zero field means its default. A [Provider] checks them, reporting each problem under its field path, such as
// Settings.ReadTimeout.
type Settings struct {
	// ReadTimeout bounds reading a whole request, body included. Zero means [DefaultReadTimeout].
	ReadTimeout time.Duration

	// ReadHeaderTimeout bounds reading a request's headers. Zero means [DefaultReadHeaderTimeout]. With TLS, net/http
	// also bounds each handshake by the smallest of ReadHeaderTimeout, ReadTimeout and WriteTimeout.
	ReadHeaderTimeout time.Duration

	// WriteTimeout bounds writing a response, from the end of the request's headers. Zero means
	// [DefaultWriteTimeout].
	WriteTimeout time.Duration

	// IdleTimeout bounds the wait for a keep-alive connection's next request. Zero means [DefaultIdleTimeout].
	IdleTimeout time.Duration

	// DrainDelay is how long the server keeps accepting connections once its serve context ends, before it drains.
	// Zero, the default, drains at once. The shutdown timeout starts once the delay has passed, so the two add up.
	DrainDelay time.Duration

	// TLSReloadInterval is the least time between checks of the server's TLS key pair and client CA files for changes.
	// Zero means tlsconfig's default.
	TLSReloadInterval time.Duration

	// UnencryptedHTTP2 makes a server with TLS disabled accept HTTP/2 with prior knowledge beside HTTP/1.1, as gRPC
	// clients speak it without TLS. With TLS enabled it changes nothing, since ALPN already offers HTTP/2 and
	// HTTP/1.1.
	UnencryptedHTTP2 bool
}

// check returns every problem with the Settings as a [configvalidator.Errors], each under its field path, such as
// Settings.ReadTimeout: [ErrNegativeTimeout] for each negative timeout, [ErrNegativeDrainDelay] for a negative
// DrainDelay and [tlsconfig.ErrNegativeReloadInterval] for a negative TLSReloadInterval, whether or not TLS is
// enabled. It's unexported, so no Validate method is promoted onto [Spec] or a Settings that embeds these, where
// configvalidator would call it in place of their own checks.
func (s Settings) check() error {
	var errs configvalidator.Errors

	timeouts := []struct {
		key   string
		value time.Duration
	}{
		{"ReadTimeout", s.ReadTimeout},
		{"ReadHeaderTimeout", s.ReadHeaderTimeout},
		{"WriteTimeout", s.WriteTimeout},
		{"IdleTimeout", s.IdleTimeout},
	}

	for _, t := range timeouts {
		if t.value < 0 {
			errs = append(errs, &configvalidator.Error{Key: settingsKey + t.key, Err: ErrNegativeTimeout})
		}
	}

	if s.DrainDelay < 0 {
		errs = append(errs, &configvalidator.Error{Key: settingsKey + "DrainDelay", Err: ErrNegativeDrainDelay})
	}

	if s.TLSReloadInterval < 0 {
		errs = append(errs, &configvalidator.Error{
			Key: settingsKey + "TLSReloadInterval",
			Err: tlsconfig.ErrNegativeReloadInterval,
		})
	}

	if len(errs) == 0 {
		return nil
	}

	return errs
}

func (s Settings) readTimeout() time.Duration {
	return cmp.Or(s.ReadTimeout, DefaultReadTimeout)
}

func (s Settings) readHeaderTimeout() time.Duration {
	return cmp.Or(s.ReadHeaderTimeout, DefaultReadHeaderTimeout)
}

func (s Settings) writeTimeout() time.Duration {
	return cmp.Or(s.WriteTimeout, DefaultWriteTimeout)
}

func (s Settings) idleTimeout() time.Duration {
	return cmp.Or(s.IdleTimeout, DefaultIdleTimeout)
}
