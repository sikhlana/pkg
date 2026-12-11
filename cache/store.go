package cache

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/fx"
)

//go:generate mockgen -typed -destination=mock_store_test.go -package=cache_test . Store,Layered

// StoreGroup is the fx group tag stores are registered in, as [NamedStore]s, which [CachesParams] reads.
// [ProvideStore] and [ProvideStores] register into it.
const StoreGroup = `group:"cache:store"`

// storeGroupFlatten registers a constructor's []NamedStore into [StoreGroup] one member per store. fx refuses flatten
// on a parameter, so only results carry it.
const storeGroupFlatten = `group:"cache:store,flatten"`

// builtStore names a [ProvideStore] constructor's result inside the private module that pairs it with its name.
const builtStore = `name:"cache:store::built"`

// The names the built-in stores are registered under.
const (
	memoryName  = "memory"
	discardName = "discard"
)

// Store keeps bytes by key, each with a lifetime that runs on the store's own clock, opened by [Store.Open] and closed
// by [Store.Close]. Building a [Store] opens nothing: clients are built and connections dialled in [Store.Open], so an
// instance no cache uses costs nothing. The [Cache] checks keys, encodes values and never passes a lifetime of
// zero or less with a value to store, so a [Store] only sees valid input. It starts no new operation before the store
// opens, through [Store.Open] or, for a [Layered] store, [Layered.OpenOver], or once its stop begins. An operation
// already in flight when the stop begins may still reach the store during or after [Store.Close]; such a call must
// never panic or race, and may return an error or a harmless success. Its methods are called concurrently. A value a
// [Store] returns must not be changed by the caller; a value passed to it may be kept, and isn't changed by the caller
// afterwards. Lifetimes have millisecond precision: a store keeps a value for its lifetime to the millisecond and
// reports what remains to the millisecond, so a store with whole-second expiry doesn't meet the contract.
type Store interface {
	// Open opens the store, proving it reachable within ctx, not only building a client. [Caches], or a standalone
	// [Cache], calls it once when the app starts if a cache uses the store, except on a [Layered] store, which it opens
	// with [Layered.OpenOver]; an error fails startup, and [Store.Close] isn't called after one, so a failed Open
	// releases what it acquired. It may be called again after [Store.Close], when the app starts again, and must then
	// reopen the store cleanly.
	Open(ctx context.Context) error

	// Get returns key's value and the lifetime it has left, or nil, 0 and a nil error when key holds none.
	Get(ctx context.Context, key string) (value []byte, ttl time.Duration, err error)

	// Put stores value under key for ttl, replacing any value and lifetime it held.
	Put(ctx context.Context, key string, value []byte, ttl time.Duration) error

	// CompareAndSwap replaces key's value with value, for ttl, only when it holds old, deciding and writing in one
	// atomic step, and reports whether it did. A nil old matches only a missing key; a nil value deletes the key, and
	// ttl is then ignored.
	CompareAndSwap(ctx context.Context, key string, old, value []byte, ttl time.Duration) (bool, error)

	// Increment adds by, which may be negative, to the decimal integer key holds, in one atomic step, keeping its
	// lifetime, and returns the result. It reports false, creating nothing, when key holds no value. It fails with
	// [ErrNotInteger] for a value that isn't a decimal integer in canonical form (an optional "-", then "0" alone or
	// digits not starting with "0", with no "+" and no spaces, as Redis's INCRBY reads them) and [ErrOverflow] for a
	// result that wouldn't fit an int64, changing nothing.
	Increment(ctx context.Context, key string, by int64) (int64, bool, error)

	// Forget removes key. Removing a missing key succeeds.
	Forget(ctx context.Context, key string) error

	// Flush removes every key this store keeps for this service, and no one else's.
	Flush(ctx context.Context) error

	// Close releases what [Store.Open], or [Layered.OpenOver], acquired. It's called once, when the app stops,
	// after every cache over the store has stopped.
	Close(ctx context.Context) error
}

// Layered is a [Store] that sits on another declared instance. When a cache uses one, the store beneath, the instance
// [Layered.Under] names, is opened first and passed to [Layered.OpenOver]; the layered store's [Store.Open] is never
// called. Whoever opened the store beneath owns it, [Caches] or a standalone [Cache]: it closes it after the layer, and
// the layer's [Store.Close] never closes it. The store beneath holds the same keys, values and lifetimes as the layer
// reports, so [Update] reads from it: a layer may answer from a copy that is stale until the layer drops it.
type Layered interface {
	Store

	// Under returns the name of the instance that sits beneath this one, matched ignoring case.
	Under() string

	// OpenOver opens this store over under, within ctx. An error fails startup, and [Store.Close] isn't called on the
	// layer after one, so a failed OpenOver releases what it acquired; under is closed by whoever opened it.
	OpenOver(ctx context.Context, under Store) error
}

// ManyStore is a [Store] that reads and writes several keys in one call. The [Cache] uses it when the store has it,
// and otherwise makes one call per key.
type ManyStore interface {
	Store

	// GetMany returns an [Entry] for each of keys, in their order, with a nil value for a key holding none.
	GetMany(ctx context.Context, keys []string) ([]Entry, error)

	// PutMany stores each of values under its key for ttl, as [Store.Put] does.
	PutMany(ctx context.Context, values map[string][]byte, ttl time.Duration) error
}

// Entry is a value [ManyStore.GetMany] read, with the lifetime it has left. A missing key's Value is nil.
type Entry struct {
	Value []byte
	TTL   time.Duration
}

// NamedStore is a member of [StoreGroup]: a store instance with the name it's declared under, which [Caches] finds it
// by, ignoring case.
type NamedStore struct {
	Name  string
	Store Store
}

// registrationParams is the input of the adapter [ProvideStore] registers to pair a built store with its name.
type registrationParams struct {
	fx.In

	Store Store `name:"cache:store::built"`
}

// ProvideStore registers the one store constructor builds from the graph under name, a fixed instance name, for
// [Caches] to hand out. constructor can take any parameters fx can supply, and returns any type that implements
// [Store], or [Layered], optionally followed by an error. Every registered store is built when cache is, so a
// constructor only keeps its inputs; a store does its work in [Store.Open] and [Store.Close], never in lifecycle hooks,
// which would run for stores no cache uses too. anns are applied to constructor after [ProvideStore]'s own [fx.As] and
// result tag, for its inputs: [fx.ParamTags] to take a tagged dependency, or [fx.From]. One that repeats what
// [ProvideStore] sets, by converting or tagging the result, fails startup with fx's error. An invalid name fails
// startup with [ErrInvalidName], and a name declared twice with [ErrDuplicateStore]. A driver with instances declared
// in config registers them with [ProvideStores].
func ProvideStore(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if !plain(name) {
		return fx.Error(fmt.Errorf("%w: %q", ErrInvalidName, name))
	}

	return fx.Module(
		"cache",
		fx.Provide(fx.Private, fx.Annotate(
			constructor,
			append([]fx.Annotation{fx.As(new(Store)), fx.ResultTags(builtStore)}, anns...)...,
		)),
		fx.Provide(fx.Annotate(func(p registrationParams) []NamedStore {
			return []NamedStore{{Name: name, Store: p.Store}}
		}, fx.ResultTags(storeGroupFlatten))),
	)
}

// ProvideStores registers the stores constructor builds from the graph, one per instance, for [Caches] to hand out by
// their names. constructor can take any parameters fx can supply, and returns []NamedStore, optionally followed by an
// error; a driver builds one store per entry of its config section. Building a store opens nothing, as for
// [ProvideStore]. anns are applied to constructor after [ProvideStores]' own result tag, for its inputs; one that tags
// the result fails startup with fx's error. An invalid name fails startup with [ErrInvalidName], and a name declared
// twice, across every driver, with [ErrDuplicateStore].
func ProvideStores(constructor any, anns ...fx.Annotation) fx.Option {
	return fx.Provide(fx.Annotate(constructor, append([]fx.Annotation{fx.ResultTags(storeGroupFlatten)}, anns...)...))
}

// plain reports whether s is non-empty and holds only ASCII letters, digits, "-", "_" and ".".
func plain(s string) bool {
	if s == "" {
		return false
	}

	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return false
		}
	}

	return true
}
