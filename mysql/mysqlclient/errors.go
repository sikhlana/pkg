package mysqlclient

import "go.saifmahmud.name/pkg/fx/fxwiring"

var (
	// ErrInvalidName fails startup for a ProvideClient given an empty name, or one with a character other than a
	// lowercase letter, a digit, "-" or "_". The error names the module and the name. It's fxwiring's ErrInvalidName.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrInvalidBuild fails startup for a ProvideClient constructor that isn't a func returning a [Spec], optionally
	// followed by an error, such as one returning the Config alone. The error names the pool and the types. It's
	// fxwiring's ErrInvalidBuild.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild
)
