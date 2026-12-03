package httpclient

import (
	"cmp"
	"errors"
	"time"

	"github.com/sikhlana/pkg/config/configvalidator"
	"github.com/sikhlana/pkg/config/configvalue"
	"github.com/sikhlana/pkg/tls/tlsconfig"
)

const (
	// DefaultTimeout bounds a whole exchange, redirects and the response body included, when Timeout is zero.
	DefaultTimeout = 30 * time.Second

	// DefaultDialTimeout bounds opening a connection when DialTimeout is zero.
	DefaultDialTimeout = 30 * time.Second

	// DefaultKeepAlive is the interval between TCP keep-alive probes when KeepAlive is zero.
	DefaultKeepAlive = 30 * time.Second

	// DefaultTLSHandshakeTimeout bounds a TLS handshake when TLSHandshakeTimeout is zero.
	DefaultTLSHandshakeTimeout = 10 * time.Second

	// DefaultIdleConnTimeout bounds how long an idle connection stays in the pool when IdleConnTimeout is zero.
	DefaultIdleConnTimeout = 90 * time.Second
)

// Config is a client's operator settings. A zero pool limit keeps net/http's default.
type Config struct {
	// Timeout bounds a whole exchange, from sending the request to reading the end of the response body, redirects
	// included. Zero means DefaultTimeout; it can't be turned off.
	Timeout time.Duration `mapstructure:"timeout"`

	// DialTimeout bounds opening a connection. Zero means DefaultDialTimeout.
	DialTimeout time.Duration `mapstructure:"dial_timeout"`

	// KeepAlive is the interval between TCP keep-alive probes on open connections. Zero means DefaultKeepAlive.
	KeepAlive time.Duration `mapstructure:"keep_alive"`

	// TLSHandshakeTimeout bounds a TLS handshake. Zero means DefaultTLSHandshakeTimeout.
	TLSHandshakeTimeout time.Duration `mapstructure:"tls_handshake_timeout"`

	// ResponseHeaderTimeout bounds the wait for a response's headers once the request is written. Zero leaves it
	// bounded by Timeout alone.
	ResponseHeaderTimeout time.Duration `mapstructure:"response_header_timeout"`

	// IdleConnTimeout bounds how long an idle connection stays in the pool. Zero means DefaultIdleConnTimeout.
	IdleConnTimeout time.Duration `mapstructure:"idle_conn_timeout"`

	// MaxIdleConns limits the idle connections kept across every host. Zero means net/http's 100.
	MaxIdleConns int `mapstructure:"max_idle_conns" validate:"gte=0"`

	// MaxIdleConnsPerHost limits the idle connections kept per host. Zero means net/http's 2.
	MaxIdleConnsPerHost int `mapstructure:"max_idle_conns_per_host" validate:"gte=0"`

	// MaxConnsPerHost limits the connections per host, dialling, active and idle; a request over the limit waits.
	// Zero means no limit.
	MaxConnsPerHost int `mapstructure:"max_conns_per_host" validate:"gte=0"`

	// TLS sets the client's TLS settings when enabled, re-reading the CA and key pair as they rotate.
	TLS tlsconfig.ClientConfig `mapstructure:"tls"`

	// Proxy chooses the proxy requests go through. The environment's proxy variables are never read.
	Proxy ProxyConfig `mapstructure:"proxy"`
}

// ProxyConfig chooses the proxy a client's requests go through.
type ProxyConfig struct {
	// URL is the proxy every request goes through, http and https targets alike, with scheme http, https or socks5,
	// and any credentials as user information. Unset connects directly. A file-backed URL is re-read as it rotates.
	//
	// Requests to localhost or a loopback address always go direct, as under net/http's own proxy selection. With the
	// TLS section enabled and a CA set, an https proxy's certificate is verified against that CA too, not the system
	// roots.
	URL configvalue.String `mapstructure:"url"`

	// NoProxy lists the hosts reached directly, matched as NO_PROXY matches them: an IP address or CIDR range, a domain
	// and its subdomains, a leading dot for subdomains only, an optional port, or * for every host.
	NoProxy []string `mapstructure:"no_proxy"`
}

// Validate returns every problem with the Config, joined, each under its config key: ErrNegativeTimeout for each
// negative timeout, and the TLS settings' own errors. The pool limits are checked by their validate tags. It reads no
// files.
func (c Config) Validate() error {
	var errs []error

	timeouts := []struct {
		key   string
		value time.Duration
	}{
		{"timeout", c.Timeout},
		{"dial_timeout", c.DialTimeout},
		{"keep_alive", c.KeepAlive},
		{"tls_handshake_timeout", c.TLSHandshakeTimeout},
		{"response_header_timeout", c.ResponseHeaderTimeout},
		{"idle_conn_timeout", c.IdleConnTimeout},
	}

	for _, t := range timeouts {
		if t.value < 0 {
			errs = append(errs, &configvalidator.Error{Key: t.key, Err: ErrNegativeTimeout})
		}
	}

	errs = append(errs, configvalidator.ValidateField(&c, &c.TLS))

	return errors.Join(errs...)
}

func (c Config) timeout() time.Duration {
	return cmp.Or(c.Timeout, DefaultTimeout)
}

func (c Config) dialTimeout() time.Duration {
	return cmp.Or(c.DialTimeout, DefaultDialTimeout)
}

func (c Config) keepAlive() time.Duration {
	return cmp.Or(c.KeepAlive, DefaultKeepAlive)
}

func (c Config) tlsHandshakeTimeout() time.Duration {
	return cmp.Or(c.TLSHandshakeTimeout, DefaultTLSHandshakeTimeout)
}

func (c Config) idleConnTimeout() time.Duration {
	return cmp.Or(c.IdleConnTimeout, DefaultIdleConnTimeout)
}
