package postgresclient

import (
	"errors"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrServiceEnvironment fails a pool's build while PGSERVICE or PGSERVICEFILE is set. pgx reads the service file
	// they name whatever the connection string says, so the build refuses rather than let the environment reach a
	// pool. The error carries the variable's name, never its value.
	ErrServiceEnvironment = errors.New("pg service environment variable set")

	// ErrMinIdleConnsAboveMaxConns fails validation, under pool.min_idle_conns, for more idle connections to keep than
	// max_conns, or its default, allows, which would keep every connection open.
	ErrMinIdleConnsAboveMaxConns = errors.New("min_idle_conns above max_conns")

	// ErrInvalidName fails startup for a ProvideClient given an empty name, or one with a character other than a
	// lowercase letter, a digit, "-" or "_". The error names the module and the name. It's fxwiring's ErrInvalidName.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrInvalidBuild fails startup for a ProvideClient constructor that isn't a func returning a [Spec], optionally
	// followed by an error, such as one returning the Config alone. The error names the pool and the types. It's
	// fxwiring's ErrInvalidBuild.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild
)
