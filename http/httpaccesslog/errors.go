package httpaccesslog

import "go.saifmahmud.name/pkg/fx/fxwiring"

var (
	// ErrInvalidName fails startup for a [ProvideMiddleware] given an empty name, or one with a character other than a
	// lowercase letter, a digit, "-" or "_". The error carries the name. It's fxwiring's sentinel, so it also matches
	// another module's invalid name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrInvalidBuild fails startup, in every command, for a [ProvideMiddleware] constructor that isn't a func returning
	// a [Spec], optionally followed by an error, such as one returning the [Config]. The error names the server and the
	// types. It's fxwiring's sentinel, so it also matches another module's invalid build.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild
)
