package postgresclient

import "errors"

var (
	// ErrServiceEnvironment fails a pool's build while PGSERVICE or PGSERVICEFILE is set. pgx reads the service file
	// they name whatever the connection string says, so the build refuses rather than let the environment reach a
	// pool. The error carries the variable's name, never its value.
	ErrServiceEnvironment = errors.New("pg service environment variable set")

	// ErrMinIdleConnsAboveMaxConns fails validation, under pool.min_idle_conns, for more idle connections to keep than
	// max_conns, or its default, allows, which would keep every connection open.
	ErrMinIdleConnsAboveMaxConns = errors.New("min_idle_conns above max_conns")

	// ErrInvalidName fails startup for a ProvideClient given an empty name, or one with a character other than a letter, a
	// digit, "-", "_" or ".". The error carries the name.
	ErrInvalidName = errors.New("invalid client name")
)
