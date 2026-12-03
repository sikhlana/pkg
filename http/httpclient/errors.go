package httpclient

import "errors"

var (
	// ErrNegativeTimeout reports a negative timeout. The error carries the timeout's key.
	ErrNegativeTimeout = errors.New("timeout must not be negative")

	// ErrInvalidProxyURL fails a client's build, and is logged for a rotated file, when the proxy URL doesn't parse,
	// has a scheme other than http, https or socks5, or has no host. The error never contains the URL, since it may
	// carry credentials.
	ErrInvalidProxyURL = errors.New("invalid proxy url")

	// ErrUnknownClient fails startup for a ProvideMiddleware naming no client ProvideClient provided. The error carries
	// the name.
	ErrUnknownClient = errors.New("unknown client")

	// ErrInvalidName fails startup for a ProvideClient or ProvideMiddleware given an empty name, or one with a character
	// other than a letter, a digit, "-", "_" or ".". The error carries the name.
	ErrInvalidName = errors.New("invalid client name")
)
