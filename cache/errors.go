package cache

import (
	"errors"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrInvalidName fails startup for a store or instance name, or a pinned store's, that's empty or holds a character
	// other than a lowercase letter, a digit, "-" or "_", and is what [Caches.Cache] returns for such a name before
	// checking its declaration. The error names cache and the name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrUndeclared fails startup for a key under the cache section naming no declared instance, an instance's store
	// naming no store it may choose, a [Settings.Default] naming no declared instance, a field of the app's store
	// sections naming no registered store, or an instance pinned to a store nobody registered, and is what
	// [Caches.Cache] returns for a name no instance is declared under, and a [Layered] instance for an instance beneath
	// it that isn't declared. The error names the key or name and the declared names, sorted. A standalone [Cache] from
	// [New] given a [Layered] store and no Under returns it at start with the name beneath only.
	ErrUndeclared = fxwiring.ErrUndeclared

	// ErrChoiceRequired fails startup for an instance's unset store with several stores it may choose, and for an unset
	// [Settings.Default] with several instances declared. The error names the key and the declared names.
	ErrChoiceRequired = fxwiring.ErrChoiceRequired

	// ErrNothingDeclared fails startup for an instance with no store it may choose, and for no instance declared at
	// all. The error names cache and the key.
	ErrNothingDeclared = fxwiring.ErrNothingDeclared

	// ErrInvalidBuild fails startup for a store constructor that doesn't return a factory of an instance's [Store], a
	// [ProvideConfig] constructor that doesn't return a [Config], and a field of the app's store sections of another
	// type than its store's section. The error names the types.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild

	// ErrDuplicateInstance fails startup for an instance declared twice, plainly or through a store module's own
	// declaration. The error carries the name.
	ErrDuplicateInstance = errors.New("duplicate cache instance")

	// ErrPinnedStore fails startup for an instance pinned to a store whose entry's store names another. The error
	// carries the instance, the store given and the pinned store.
	ErrPinnedStore = errors.New("store other than the pinned one")

	// ErrStarted is returned by [Caches.Cache] for a name no cache was asked for under while the app runs: a cache built
	// then would never open.
	ErrStarted = errors.New("cache asked for after start")

	// ErrDuplicateStore fails startup when two stores are registered under one name, pinned or not. The error carries
	// the name.
	ErrDuplicateStore = errors.New("duplicate store name")

	// ErrLayeredUnder fails startup when the instance a [Layered] instance sits on is itself [Layered]. The error
	// carries both names.
	ErrLayeredUnder = errors.New("layered store beneath a layered store")

	// ErrInvalidKey is returned by every operation given a key that is empty, longer than 1024 bytes, or holds "#".
	// The store isn't called. The error carries the key.
	ErrInvalidKey = errors.New("invalid cache key")

	// ErrInvalidLifetime is returned by [Cache.Flexible] when its fresh window isn't greater than zero and less than
	// its lifetime. The store isn't called. The error carries both durations.
	ErrInvalidLifetime = errors.New("invalid cache lifetime")

	// ErrNotInteger is returned by [Cache.Increment] and [Cache.IncrementOrAdd], and by a [Store]'s Increment, when the
	// key holds a value that isn't a decimal integer in canonical form: an optional "-", then "0" alone or digits not
	// starting with "0", with no "+" and no spaces. The value is unchanged.
	ErrNotInteger = errors.New("cache value is not an integer")

	// ErrOverflow is returned by [Cache.Increment] and [Cache.IncrementOrAdd], and by a [Store]'s Increment, when the
	// result wouldn't fit an int64. The value is unchanged.
	ErrOverflow = errors.New("cache counter overflow")

	// ErrContended is returned by [Cache.Touch], [Cache.Pull], [Cache.Update] and [Cache.IncrementOrAdd] when
	// concurrent writes to the key keep beating their compare-and-swap, so they can't tell what the key holds.
	ErrContended = errors.New("cache key contended")

	// ErrLoaderPanic is returned by [Cache.Remember] and [Cache.Flexible] to every caller waiting on a load whose
	// loader panicked, with nothing stored. The error carries the panic's value and stack.
	ErrLoaderPanic = errors.New("cache loader panicked")

	// ErrNotStarted is returned by every cache operation while the cache's store isn't open, before the app has
	// started or once it has begun to stop. The store isn't called.
	ErrNotStarted = errors.New("cache not started")
)
