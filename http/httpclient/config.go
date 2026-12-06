package httpclient

import (
	"cmp"
	"time"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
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

// Config is a client's operator settings. A zero pool limit keeps net/http's default. A negative timeout or limit
// fails its validate tag, and the TLS settings are checked by their own Validate, so every problem is reported at once.
type Config struct {
	// Timeout bounds a whole exchange, from sending the request to reading the end of the response body, redirects
	// included. Zero means DefaultTimeout; it can't be turned off.
	Timeout time.Duration `mapstructure:"timeout" validate:"gte=0"`

	// DialTimeout bounds opening a connection. Zero means DefaultDialTimeout.
	DialTimeout time.Duration `mapstructure:"dial_timeout" validate:"gte=0"`

	// KeepAlive is the interval between TCP keep-alive probes on open connections. Zero means DefaultKeepAlive.
	KeepAlive time.Duration `mapstructure:"keep_alive" validate:"gte=0"`

	// TLSHandshakeTimeout bounds a TLS handshake. Zero means DefaultTLSHandshakeTimeout.
	TLSHandshakeTimeout time.Duration `mapstructure:"tls_handshake_timeout" validate:"gte=0"`

	// ResponseHeaderTimeout bounds the wait for a response's headers once the request is written. Zero leaves it
	// bounded by Timeout alone.
	ResponseHeaderTimeout time.Duration `mapstructure:"response_header_timeout" validate:"gte=0"`

	// IdleConnTimeout bounds how long an idle connection stays in the pool. Zero means DefaultIdleConnTimeout.
	IdleConnTimeout time.Duration `mapstructure:"idle_conn_timeout" validate:"gte=0"`

	// MaxIdleConns limits the idle connections kept across every host. Zero means net/http's 100.
	MaxIdleConns int `mapstructure:"max_idle_conns" validate:"gte=0"`

	// MaxIdleConnsPerHost limits the idle connections kept per host. Zero means net/http's 2.
	MaxIdleConnsPerHost int `mapstructure:"max_idle_conns_per_host" validate:"gte=0"`

	// MaxConnsPerHost limits the connections per host, dialling, active and idle; a request over the limit waits.
	// Zero means no limit.
	MaxConnsPerHost int `mapstructure:"max_conns_per_host" validate:"gte=0"`

	// TLS sets the client's TLS settings when enabled, re-reading the CA and key pair as they rotate. Its problems are
	// reported under tls.
	TLS tlsconfig.ClientConfig `mapstructure:"tls"`

	// Proxy chooses the proxy requests go through. The environment's proxy variables are never read.
	Proxy ProxyConfig `mapstructure:"proxy"`

	// External marks a client that calls hosts outside the system, such as third-party APIs. On an instrumented client
	// its requests carry the trace context but not the caller's baggage. It does nothing on a client that isn't
	// instrumented.
	External bool `mapstructure:"external"`
}

// ProxyConfig chooses the proxy a client's requests go through.
type ProxyConfig struct {
	// URL is the proxy every request goes through, http and https targets alike, with scheme http, https or socks5,
	// and any credentials as user information. Unset connects directly. A file-backed URL is re-read as it rotates.
	//
	// Requests to localhost or a loopback address always go direct, as under net/http's own proxy selection.
	//
	// An https proxy is dialled with the TLS section's settings. With a CA set, the proxy's certificate is verified
	// against that CA too, not the system roots. With server_name set, the proxy is verified under that name rather than
	// its own host, and is offered the client key pair, since net/http only names the proxy when server_name is empty.
	URL configvalue.String `mapstructure:"url"`

	// NoProxy lists the hosts reached directly, matched as NO_PROXY matches them: an IP address or CIDR range, a domain
	// and its subdomains, a leading dot for subdomains only, an optional port, or * for every host.
	NoProxy []string `mapstructure:"no_proxy"`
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
