package httpclient

import (
	"errors"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrInvalidProxyURL fails a client's build, and is logged for a rotated file, when the proxy URL doesn't parse,
	// has a scheme other than http, https or socks5, or has no host. The error never contains the URL, since it may
	// carry credentials.
	ErrInvalidProxyURL = errors.New("invalid proxy url")

	// ErrUnknownClient fails startup for a [ProvideMiddleware] naming no client [ProvideClient] provided. The error
	// carries the name.
	ErrUnknownClient = errors.New("unknown client")

	// ErrInvalidName fails startup for a [ProvideClient] or [ProvideMiddleware] given an empty name, or one with a
	// character other than a lowercase letter, a digit, "-" or "_". The error carries the name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrInvalidBuild fails startup, in every command, for a [ProvideClient] constructor that isn't a func returning a
	// [Spec], optionally followed by an error, such as one returning a bare [Config]. The error names the client and
	// the types.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild
)
