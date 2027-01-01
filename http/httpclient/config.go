package httpclient

import (
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// Config is a client's operator config: the dialer it connects through, its TLS settings, its proxy, and whether it
// calls outside the system. The TLS settings are checked by their own Validate, so every problem is reported at once.
// The client's timeouts, pool limits and reload interval are the developer's [Settings].
type Config struct {
	// Dialer names the one of the app's dialers that every connection the client makes goes through, those to its proxy
	// included. Host names are then resolved on the dialer's far side, where a loopback address is the far side's own.
	// Unset connects without one. The [Provider] checks that the app has it.
	Dialer string `mapstructure:"dialer"`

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
	// and any credentials as user information. Unset uses no proxy. A file-backed URL is re-read as it rotates.
	//
	// Requests to localhost or a loopback address always skip the proxy, as under net/http's own proxy selection. On a
	// client with a dialer they still go through that.
	//
	// An https proxy is dialled with the TLS section's settings. With a CA set, the proxy's certificate is verified
	// against that CA too, not the system roots. With server_name set, the proxy is verified under that name rather than
	// its own host, and is offered the client key pair, since net/http only names the proxy when server_name is empty.
	URL configvalue.String `mapstructure:"url"`

	// NoProxy lists the hosts that skip the proxy, matched as NO_PROXY matches them: an IP address or CIDR range, a
	// domain and its subdomains, a leading dot for subdomains only, an optional port, or * for every host. On a client
	// with a dialer they're still reached through that.
	NoProxy []string `mapstructure:"no_proxy"`
}
