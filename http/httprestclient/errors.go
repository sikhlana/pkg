package httprestclient

import (
	"errors"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrNilClient fails a Provider build given a nil *http.Client, rather than let resty build a transport of its own.
	ErrNilClient = errors.New("nil http client")

	// ErrInvalidName fails startup for a [ProvideClient] given an empty name, or one with a character other than a
	// lowercase letter, a digit, "-" or "_". The error carries the name. It's fxwiring's sentinel, so it also matches
	// another module's invalid name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrInvalidBuild fails startup, in every command, for a [ProvideClient] constructor that isn't a func returning a
	// [Spec], optionally followed by an error, such as one returning a bare [Config]. The error names the client and
	// the types. It's fxwiring's sentinel, so it also matches another module's invalid build.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild
)
