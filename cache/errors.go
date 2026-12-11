package cache

import "errors"

var (
	// ErrUnknownName is returned for a name, empty included, that matches no declared instance, ignoring case: from
	// [Config.Default], which fails startup, a [Layered] instance's [Layered.Under], or [Caches.Cache]. The error carries
	// the name, and, from [Caches] and [Module], the declared names, sorted. A standalone [Cache] from [New] given a
	// [Layered] store and no Under returns it at start with the name beneath only.
	ErrUnknownName = errors.New("unknown cache store")

	// ErrStarted is returned by [Caches.Cache] for a name no cache was asked for under while the app runs: a cache built
	// then would never open.
	ErrStarted = errors.New("cache asked for after start")

	// ErrDuplicateStore fails startup when two instances are declared under one name, ignoring case, across every
	// driver and the built-in memory and discard. The error carries the name.
	ErrDuplicateStore = errors.New("duplicate store name")

	// ErrInvalidName fails startup for an instance name that is empty or holds a character other than a letter, a
	// digit, "-", "_" or ".". The error carries the name.
	ErrInvalidName = errors.New("invalid store name")

	// ErrLayeredUnder fails startup when the instance a [Layered] instance sits on is itself [Layered]. The error
	// carries both names.
	ErrLayeredUnder = errors.New("layered store beneath a layered store")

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

	// ErrContended is returned by [Cache.Touch], [Pull], [Update] and [Cache.IncrementOrAdd] when concurrent writes to
	// the key keep beating their compare-and-swap, so they can't tell what the key holds.
	ErrContended = errors.New("cache key contended")

	// ErrLoaderPanic is returned by [Remember] and [Flexible] to every caller waiting on a load whose loader panicked,
	// with nothing stored. The error carries the panic's value and stack.
	ErrLoaderPanic = errors.New("cache loader panicked")

	// ErrNotStarted is returned by every cache operation while the cache's store isn't open, before the app has
	// started or once it has begun to stop. The store isn't called.
	ErrNotStarted = errors.New("cache not started")
)
