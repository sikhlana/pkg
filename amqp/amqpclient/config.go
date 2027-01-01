package amqpclient

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// DefaultVhost is the virtual host a connection opens when Vhost is empty.
const DefaultVhost = "/"

// Config is a connection's operator settings, as separate fields rather than a URL, so a file-backed password can
// rotate. Its timeouts, heartbeat and reconnect interval are the developer's, in the [Settings] beside it in a
// [Spec]. Its fields carry no validate tags, so Validate always runs and reports every problem at once, each under its
// key.
type Config struct {
	// Addrs are the brokers' host:port addresses, an IPv6 host in brackets, tried in turn on every connect and reconnect
	// until one accepts. Required.
	Addrs []string `mapstructure:"addrs"`

	// Dialer names the one of the app's dialers that every connect and reconnect goes through, for each address. Host
	// names are then resolved on the dialer's far side. Unset connects directly. The [Provider] checks that the app has
	// it.
	Dialer string `mapstructure:"dialer"`

	// User is the user the connection authenticates as. Required.
	User string `mapstructure:"user"`

	// Password is the user's password, re-read on every connect, so a rotated file is picked up by the next connection
	// made after the reload interval. Unset authenticates with amqp091's default password, guest.
	Password configvalue.String `mapstructure:"password"`

	// Vhost is the virtual host the connection opens. Empty means DefaultVhost.
	Vhost string `mapstructure:"vhost"`

	// TLS sets the connection's TLS settings when enabled, re-reading the CA and key pair as they rotate. Each broker is
	// verified under the host it's dialled at unless server_name is set. Its problems are reported under tls.
	TLS tlsconfig.ClientConfig `mapstructure:"tls"`
}

// Validate returns every problem, joined, each under its key: no addresses or no user, as the required tag reports
// it; an invalid address with ErrInvalidAddress; ErrServerNameRequired; and the TLS settings' own errors. It reads no
// files.
func (c Config) Validate() error {
	var errs []error

	required := &configvalidator.RuleError{Tag: "required"}

	if len(c.Addrs) == 0 {
		errs = append(errs, &configvalidator.Error{Key: "addrs", Err: required})
	}

	if c.User == "" {
		errs = append(errs, &configvalidator.Error{Key: "user", Err: required})
	}

	ipAddr := false

	for i, addr := range c.Addrs {
		host, valid := splitAddress(addr)

		if !valid {
			errs = append(errs, &configvalidator.Error{Key: fmt.Sprintf("addrs[%d]", i), Err: ErrInvalidAddress})

			continue
		}

		if _, err := netip.ParseAddr(host); err == nil {
			ipAddr = true
		}
	}

	verifiesWithCA := c.TLS.Enabled && c.TLS.CA.IsSet() && !c.TLS.InsecureSkipVerify

	if verifiesWithCA && c.TLS.ServerName == "" && len(c.Addrs) > 1 && ipAddr {
		errs = append(errs, &configvalidator.Error{Key: "tls.server_name", Err: ErrServerNameRequired})
	}

	errs = append(errs, configvalidator.ValidateField(&c, &c.TLS))

	return errors.Join(errs...)
}

// splitAddress returns addr's host, and whether addr is a non-empty host and a port from 1 to 65535, as
// net.SplitHostPort splits it, that amqp091 can parse in the URL the resolver builds. An address amqp091 can't parse
// would fail every connect with an error carrying the whole URL, password included.
func splitAddress(addr string) (string, bool) {
	host, port, err := net.SplitHostPort(addr)

	if err != nil || host == "" {
		return "", false
	}

	n, err := strconv.ParseUint(port, 10, 16)

	if err != nil || n == 0 {
		return "", false
	}

	_, err = amqp.ParseURI(amqpURL(url.User("user"), addr))
	if err != nil {
		return "", false
	}

	return host, true
}

func (c Config) vhost() string {
	return cmp.Or(c.Vhost, DefaultVhost)
}
