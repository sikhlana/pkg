package cache

import (
	"context"
	"fmt"
	"reflect"
	"time"

	"go.uber.org/fx"
)

//go:generate mockgen -typed -destination=mock_store_test.go -package=cache_test . Store,Layered

// storeGroup is the private group tag [ProvideStore] and [ProvidePinnedStore] register stores in.
const storeGroup = `group:"cache:store::registered"`

// builtFactory names a store constructor's factory inside the private module that registers it.
const builtFactory = `name:"cache:factory::built"`

// The names the stores cache itself offers are registered under.
const (
	memoryName  = "memory"
	discardName = "discard"
)

// Store keeps bytes by key, each with a lifetime that runs on the store's own clock, opened by [Store.Open] and closed
// by [Store.Close]. Building a [Store] opens nothing: clients are built and connections dialled in [Store.Open], so an
// instance no cache uses costs nothing beyond its build. The [Cache] checks keys, encodes values and never passes a
// lifetime of zero or less with a value to store, so a [Store] only sees valid input. It starts no new operation before
// the store opens, through [Store.Open] or, for a [Layered] store, [Layered.OpenOver], or once its stop begins. An
// operation already in flight when the stop begins may still reach the store during or after [Store.Close]; such a call
// must never panic or race, and may return an error or a harmless success. Its methods are called concurrently. A value
// a [Store] returns must not be changed by the caller; a value passed to it may be kept, and isn't changed by the
// caller afterwards. Lifetimes have millisecond precision: a store keeps a value for its lifetime to the millisecond
// and reports what remains to the millisecond, so a store with whole-second expiry doesn't meet the contract.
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

	// Under returns the name of the instance that sits beneath this one, matched exactly.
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

// storeRegistration is a registered store: its name, whether it serves only instances pinned to it, the section type
// its factory takes, and the factory, which builds one instance's [Store] from the instance's name and section.
type storeRegistration struct {
	name    string
	pinned  bool
	section reflect.Type
	factory reflect.Value
}

// build returns the [Store] of the instance name, built by the factory from section, of the registration's section
// type.
func (r storeRegistration) build(name string, section reflect.Value) (Store, error) {
	out := r.factory.Call([]reflect.Value{reflect.ValueOf(name), section})

	if len(out) == 2 && !out[1].IsNil() {
		err, _ := reflect.TypeAssert[error](out[1])

		return nil, fmt.Errorf("building cache instance %s: %w", name, err)
	}

	store, _ := reflect.TypeAssert[Store](out[0]) // The factory's shape was checked when the store was registered.

	return store, nil
}

// registrationParams is the input of the adapter a store registration pairs its factory with its name through.
type registrationParams struct {
	fx.In

	Factory any `name:"cache:factory::built"`
}

// ProvideStore registers the store name, which a declared instance not pinned to another store may choose with its
// store key. constructor can take any parameters fx can supply, and returns a factory, optionally followed by an
// error: a func taking an instance's name and its section for this store, of the store's own section type, and
// returning the instance's store, any type implementing [Store] or [Layered], optionally followed by an error. The
// factory runs at startup once for every declared instance that resolves to the store, whether or not a cache uses it,
// given the instance's section from [Config], or the zero section when it has none, so a check across the store's
// instances fails startup; building a store opens nothing, which [Store.Open] does. anns are applied to constructor
// after [ProvideStore]'s own, for its inputs: [fx.ParamTags] to take a tagged dependency, or [fx.From]. One that
// converts or tags the result fails startup with fx's error. An invalid name fails startup with [ErrInvalidName], a
// name registered twice with [ErrDuplicateStore], and a constructor of another shape, or the name memory, which
// [ProvideMemory] keeps for cache's own store, with [ErrInvalidBuild].
func ProvideStore(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if err := checkReserved(name); err != nil {
		return fx.Error(err)
	}

	return provideStore(name, false, constructor, anns)
}

// ProvidePinnedStore registers the store name as [ProvideStore] does, but to serve only the instances
// [ProvideInstance] pins to it with [PinStore], such as a layer's: it isn't among the stores an instance chooses from,
// so registering it doesn't make every plain instance name its store.
func ProvidePinnedStore(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if err := checkReserved(name); err != nil {
		return fx.Error(err)
	}

	return provideStore(name, true, constructor, anns)
}

// checkReserved fails with [ErrInvalidBuild] for memory, the name of cache's own memory store, which [ProvideMemory]
// registers and whose section every instance's entry holds, so no other store's section can sit under it.
func checkReserved(name string) error {
	if name == memoryName {
		return fmt.Errorf(
			"%w: cache: store name %q is reserved for cache's memory store, which ProvideMemory registers",
			ErrInvalidBuild,
			name,
		)
	}

	return nil
}

// provideStore registers the store name, pinned or not, after checking its name and constructor.
func provideStore(name string, pinned bool, constructor any, anns []fx.Annotation) fx.Option {
	if err := wiring.CheckName(name); err != nil {
		return fx.Error(err)
	}

	section, err := factorySection(name, reflect.TypeOf(constructor))
	if err != nil {
		return fx.Error(err)
	}

	return wiring.Module(
		fx.Provide(fx.Private, fx.Annotate(
			constructor,
			append([]fx.Annotation{fx.As(new(any)), fx.ResultTags(builtFactory)}, anns...)...,
		)),
		fx.Provide(fx.Annotate(func(p registrationParams) storeRegistration {
			return storeRegistration{name: name, pinned: pinned, section: section, factory: reflect.ValueOf(p.Factory)}
		}, fx.ResultTags(storeGroup))),
	)
}

// factorySection returns the section type of the factory ct, a store constructor's type, returns, failing with
// [ErrInvalidBuild] unless ct is a func returning one factory, optionally followed by an error, that takes a string and
// a section and returns a [Store], optionally followed by an error.
func factorySection(name string, ct reflect.Type) (reflect.Type, error) {
	errorType, storeType := reflect.TypeFor[error](), reflect.TypeFor[Store]()

	returnsOne := func(t reflect.Type, want func(reflect.Type) bool) bool {
		return t.NumOut() == 1 && want(t.Out(0)) || t.NumOut() == 2 && want(t.Out(0)) && t.Out(1) == errorType
	}

	isFactory := func(t reflect.Type) bool {
		return t.Kind() == reflect.Func && !t.IsVariadic() && t.NumIn() == 2 && t.In(0) == reflect.TypeFor[string]() &&
			returnsOne(t, func(out reflect.Type) bool { return out.Implements(storeType) })
	}

	if ct == nil || ct.Kind() != reflect.Func || !returnsOne(ct, isFactory) {
		return nil, fmt.Errorf("%w: cache: store %q: constructor is %v, not a func returning a factory, optionally "+
			"followed by an error, that takes an instance's name and section and returns a cache.Store, optionally "+
			"followed by an error", ErrInvalidBuild, name, ct)
	}

	return ct.Out(0).In(1), nil
}
