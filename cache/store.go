package cache

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.uber.org/fx"
)

//go:generate mockgen -typed -destination=mock_store_test.go -package=cache_test . Store,Layered

// StoreGroup is the fx group tag stores are registered in. [ProvideStore] registers into it, under the name
// [Config.Mode] selects a store by.
const StoreGroup = `group:"cache:store"`

// builtStore names a [ProvideStore] constructor's result inside the private module that pairs it with its name;
// selectedStore names the store [Config.Mode] selects, and underStore the one beneath it when it's [Layered], which the
// [Cache] takes.
const (
	builtStore    = `name:"cache:store::built"`
	selectedStore = `name:"cache:store::selected"`
	underStore    = `name:"cache:store::under"`
)

// The names the built-in stores are registered under.
const (
	memoryMode  = "memory"
	discardMode = "discard"
)

// Store keeps bytes by key, each with a lifetime that runs on the store's own clock, opened by [Store.Open] and closed
// by [Store.Close]. Building a [Store] opens nothing: clients are built and connections dialled in [Store.Open], so a
// store the mode doesn't select costs nothing. The [Cache] checks keys, encodes values and never passes a lifetime of
// zero or less with a value to store, so a [Store] only sees valid input. It starts no new operation before the store
// opens, through [Store.Open] or, for a [Layered] store, [Layered.OpenOver], or once its stop begins. An operation
// already in flight when the stop begins may still reach the store during or after [Store.Close]; such a call must
// never panic or race, and may return an error or a harmless success. Its methods are called concurrently. A value a
// [Store] returns must not be changed by the caller; a value passed to it may be kept, and isn't changed by the caller
// afterwards. Lifetimes have millisecond precision: a store keeps a value for its lifetime to the millisecond and
// reports what remains to the millisecond, so a store with whole-second expiry doesn't meet the contract.
type Store interface {
	// Open opens the store, proving it reachable within ctx, not only building a client. The [Cache] calls it when the
	// app starts, except on a [Layered] store, which it opens with [Layered.OpenOver]; an error fails startup, and the
	// [Cache] doesn't call [Store.Close] after one, so a failed Open releases what it acquired. It may be called again
	// after [Store.Close], when the app starts again, and must then reopen the store cleanly.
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

	// Close releases what [Store.Open], or [Layered.OpenOver], acquired. The [Cache] calls it once, when the app stops.
	Close(ctx context.Context) error
}

// Layered is a [Store] that sits on another registered store. When the mode selects one, the [Cache] opens the store
// [Layered.Under] names first and passes it to [Layered.OpenOver]; it never calls the layered store's [Store.Open].
// The [Cache] owns the store beneath: it closes it after the layer, and the layer's [Store.Close] never closes it.
type Layered interface {
	Store

	// Under returns the name of the store that sits beneath this one.
	Under() string

	// OpenOver opens this store over under, within ctx. An error fails startup, and the [Cache] doesn't call
	// [Store.Close] on the layer after one, so a failed OpenOver releases what it acquired; the [Cache] closes under.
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

// registration is a member of [StoreGroup]: a store with the name it was registered under.
type registration struct {
	name  string
	store Store
}

// registrationParams is the input of the adapter [ProvideStore] registers to pair a built store with its name.
type registrationParams struct {
	fx.In

	Store Store `name:"cache:store::built"`
}

// selectParams is the input of the selection [Module] runs.
type selectParams struct {
	fx.In

	Config Config
	Stores []registration `group:"cache:store"`
}

// ProvideStore registers the store constructor builds from the graph under name, for [Config.Mode] to select.
// constructor can take any parameters fx can supply, and returns any type that implements [Store], or [Layered],
// optionally followed by an error. Every registered store is built when cache is, so a constructor only keeps its
// inputs; a store does its work in [Store.Open] and [Store.Close], never in lifecycle hooks, which would run for stores
// the mode doesn't select too. anns are applied to constructor after [ProvideStore]'s own [fx.As] and result tag, for
// its inputs: [fx.ParamTags] to take a tagged dependency, or [fx.From]. One that repeats what [ProvideStore] sets, by
// converting or tagging the result, fails startup with fx's error. An invalid name fails startup with
// [ErrInvalidName], and a name registered twice with [ErrDuplicateStore].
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
		fx.Provide(fx.Annotate(func(p registrationParams) registration {
			return registration{name: name, store: p.Store}
		}, fx.ResultTags(StoreGroup))),
	)
}

// selectStores returns the store registered under p.Config.Mode and, when it's [Layered], the store its
// [Layered.Under] names, or nil. It fails with [ErrDuplicateStore] for the first name, in sorted order, registered
// twice, with [ErrUnknownMode] when no store has the mode's name or the name beneath it, and with [ErrLayeredUnder]
// when the store beneath is itself [Layered].
func selectStores(p selectParams) (Store, Store, error) {
	names := make([]string, 0, len(p.Stores))

	for _, r := range p.Stores {
		names = append(names, r.name)
	}

	slices.Sort(names)

	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return nil, nil, fmt.Errorf("%w: %q", ErrDuplicateStore, names[i])
		}
	}

	selected, ok := find(p.Stores, p.Config.Mode)

	if !ok {
		return nil, nil, fmt.Errorf("%w: %q, registered: %s", ErrUnknownMode, p.Config.Mode, strings.Join(names, ", "))
	}

	layered, ok := selected.(Layered)

	if !ok {
		return selected, nil, nil
	}

	under, ok := find(p.Stores, layered.Under())

	if !ok {
		return nil, nil, fmt.Errorf("%w: %q beneath %q, registered: %s",
			ErrUnknownMode, layered.Under(), p.Config.Mode, strings.Join(names, ", "))
	}

	if _, nested := under.(Layered); nested {
		return nil, nil, fmt.Errorf("%w: %q beneath %q", ErrLayeredUnder, layered.Under(), p.Config.Mode)
	}

	return selected, under, nil
}

// find returns the store registered under name.
func find(registrations []registration, name string) (Store, bool) {
	for _, r := range registrations {
		if r.name == name {
			return r.store, true
		}
	}

	return nil, false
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
