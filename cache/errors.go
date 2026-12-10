package cache

import "errors"

var (
	// ErrUnknownMode fails startup when [Config.Mode] names no registered connector, or is empty, and when a [Layered]
	// connector's [Layered.Under] names none. The error carries the mode and the registered names.
	ErrUnknownMode = errors.New("unknown cache mode")

	// ErrDuplicateConnector fails startup when two connectors are registered under one name. The error carries the
	// name.
	ErrDuplicateConnector = errors.New("duplicate connector name")

	// ErrInvalidName fails startup for a [ProvideConnector] given an empty name, or one with a character other than a
	// letter, a digit, "-", "_" or ".". The error carries the name.
	ErrInvalidName = errors.New("invalid connector name")

	// ErrLayeredUnder fails startup when the connector a [Layered] connector sits on is itself [Layered]. The error
	// carries both names.
	ErrLayeredUnder = errors.New("layered connector beneath a layered connector")

	// ErrInvalidKey is returned by every operation given a key that is empty, longer than 1024 bytes, or holds "#".
	// The store isn't called. The error carries the key.
	ErrInvalidKey = errors.New("invalid cache key")

	// ErrInvalidLifetime is returned by [Flexible] when its fresh window isn't greater than zero and less than its
	// lifetime. The store isn't called. The error carries both durations.
	ErrInvalidLifetime = errors.New("invalid cache lifetime")

	// ErrNotInteger is returned by [Cache.Increment] and [Cache.IncrementOrAdd], and by a [Store]'s Increment, when the
	// key holds a value that isn't a decimal integer in canonical form: an optional "-", then "0" alone or digits not
	// starting with "0", with no "+" and no spaces. The value is unchanged.
	ErrNotInteger = errors.New("cache value is not an integer")

	// ErrOverflow is returned by [Cache.Increment] and [Cache.IncrementOrAdd], and by a [Store]'s Increment, when the
	// result wouldn't fit an int64. The value is unchanged.
	ErrOverflow = errors.New("cache counter overflow")

	// ErrContended is returned by [Cache.Touch], [Pull] and [Cache.IncrementOrAdd] when concurrent writes to the key
	// keep beating their compare-and-swap, so they can't tell what the key holds.
	ErrContended = errors.New("cache key contended")

	// ErrLoaderPanic is returned by [Remember] and [Flexible] to every caller waiting on a load whose loader panicked,
	// with nothing stored. The error carries the panic's value and stack.
	ErrLoaderPanic = errors.New("cache loader panicked")

	// ErrNotStarted is returned by every cache operation while the selected connector's store isn't open, before the
	// app has started or once it has begun to stop. The store isn't called.
	ErrNotStarted = errors.New("cache not started")
)
