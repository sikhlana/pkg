package httpserver

import (
	"cmp"
	"errors"
	"net"
	"strconv"
	"time"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpserver/clientip"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// DefaultShutdownTimeout bounds draining in-flight requests when [Config.ShutdownTimeout] is zero.
const DefaultShutdownTimeout = 10 * time.Second

// Config is a server's operator settings: where it listens, how long it may drain, its TLS and the proxies it trusts.
// Its request timeouts are the developer's [Settings]. A zero TrustedProxies trusts no proxy.
type Config struct {
	// Host is the hostname or IP address the server listens on. Empty means every interface.
	Host string `mapstructure:"host" validate:"omitempty,hostname_rfc1123|ip"`

	// Port is the TCP port the server listens on. Zero picks a free port, which Server.Addr reports once bound.
	Port int `mapstructure:"port" validate:"gte=0,lte=65535"`

	// ShutdownTimeout bounds draining in-flight requests once the server is told to stop; connections still active
	// after it are closed. Zero means DefaultShutdownTimeout.
	ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"`

	// TLS serves HTTPS, with HTTP/2, when enabled, re-reading the key pair and client CAs as they rotate.
	TLS tlsconfig.ServerConfig `mapstructure:"tls"`

	// TrustedProxies are the proxies whose X-Forwarded-For entries the server believes when it resolves a request's
	// client IP. See clientip.FromRequest.
	TrustedProxies clientip.TrustedProxies `mapstructure:"trusted_proxies"`

	// PublicEndpoint marks a server facing clients you don't control. On an instrumented server, each request's span
	// starts a new trace linked to the caller's instead of continuing it, and the caller's baggage is dropped, so a
	// client can't force sampling or push baggage downstream. It does nothing on a server that isn't instrumented.
	PublicEndpoint bool `mapstructure:"public_endpoint"`
}

// Validate returns every problem with the Config, joined, each under its config key: [ErrNegativeTimeout] for a
// negative shutdown_timeout, and the TLS settings' own errors. The host, the port and each trusted_proxies.additional
// entry are checked by their validate tags. It reads no files.
func (c Config) Validate() error {
	var errs []error

	if c.ShutdownTimeout < 0 {
		errs = append(errs, &configvalidator.Error{Key: "shutdown_timeout", Err: ErrNegativeTimeout})
	}

	errs = append(errs, configvalidator.ValidateField(&c, &c.TLS))

	return errors.Join(errs...)
}

func (c Config) address() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

func (c Config) shutdownTimeout() time.Duration {
	return cmp.Or(c.ShutdownTimeout, DefaultShutdownTimeout)
}
