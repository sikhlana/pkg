package amqpclient

import "errors"

var (
	// ErrInvalidName fails startup for a ProvideClient given an empty name, or one with a character other than a
	// letter, a digit, "-", "_" or ".". The error carries the name.
	ErrInvalidName = errors.New("invalid client name")

	// ErrInvalidAddress fails validation, under addrs[i], for an address that isn't a non-empty host, a host name or an
	// IP address with an IPv6 one in brackets, followed by a colon and a port from 1 to 65535, or that amqp091 can't
	// parse in the URL the connection dials.
	ErrInvalidAddress = errors.New("invalid address")

	// ErrServerNameRequired fails validation, under tls.server_name, for TLS verifying with a CA, insecure_skip_verify
	// off, and several addresses, any of them an IP address, without a server name: crypto/tls sends no name for an IP
	// address, so tlsconfig's verifier would have none to check that broker's certificate against.
	ErrServerNameRequired = errors.New("server_name required for several addresses with an IP address among them")
)
