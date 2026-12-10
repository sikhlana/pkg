package cache

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.uber.org/fx"
)

//go:generate mockgen -typed -destination=mock_store_test.go -package=cache_test . Connector,Store,Layered

// ConnectorGroup is the fx group tag connectors are registered in. [ProvideConnector] registers into it, under the name
// [Config.Mode] selects a connector by.
const ConnectorGroup = `group:"cache:connector"`

// builtConnector names a [ProvideConnector] constructor's result inside the private module that pairs it with its name;
// selectedConnector names the connector [Config.Mode] selects, and underConnector the one beneath it when it's
// [Layered], which the [Cache] takes.
const (
	builtConnector    = `name:"cache:connector::built"`
	selectedConnector = `name:"cache:connector::selected"`
	underConnector    = `name:"cache:connector::under"`
)

// The names the built-in connectors are registered under.
const (
	memoryMode  = "memory"
	discardMode = "discard"
)

// Connector opens a cache store. Building a [Connector] opens nothing: clients are built and connections dialled in
// [Connector.Open], so a connector the mode doesn't select costs nothing.
type Connector interface {
	// Open opens the store, proving it reachable within ctx, not only building a client. The [Cache] calls it once,
	// when the app starts; an error fails startup.
	Open(ctx context.Context) (Store, error)
}

// Layered is a [Connector] whose store sits on another registered store. When the mode selects one, the [Cache] opens
// the connector [Layered.Under] names first and passes its store to [Layered.OpenOver]; it never calls the layered
// connector's [Connector.Open]. The [Cache] owns the store beneath: it closes it after the layer's store, and the
// layer's [Store.Close] never closes it.
type Layered interface {
	Connector

	// Under returns the name of the connector whose store sits beneath this one.
	Under() string

	// OpenOver opens this connector's store over under, within ctx. An error fails startup.
	OpenOver(ctx context.Context, under Store) (Store, error)
}

// Store keeps bytes by key, each with a lifetime that runs on the store's own clock. The [Cache] checks keys, encodes
// values and never passes a lifetime of zero or less with a value to store, so a [Store] only sees valid input. Its
// methods are called concurrently. A value a [Store] returns must not be changed by the caller; a value passed to it
// may be kept, and isn't changed by the caller afterwards. Lifetimes have millisecond precision: a store keeps a value
// for its lifetime to the millisecond and reports what remains to the millisecond, so a store with whole-second expiry
// doesn't meet the contract.
type Store interface {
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

	// Close releases what [Connector.Open] acquired. The [Cache] calls it once, when the app stops.
	Close(ctx context.Context) error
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

// registration is a member of [ConnectorGroup]: a connector with the name it was registered under.
type registration struct {
	name      string
	connector Connector
}

// registrationParams is the input of the adapter [ProvideConnector] registers to pair a built connector with its name.
type registrationParams struct {
	fx.In

	Connector Connector `name:"cache:connector::built"`
}

// selectParams is the input of the selection [Module] runs.
type selectParams struct {
	fx.In

	Config     Config
	Connectors []registration `group:"cache:connector"`
}

// ProvideConnector registers the connector constructor builds from the graph under name, for [Config.Mode] to select.
// constructor can take any parameters fx can supply, and returns any type that implements [Connector], or [Layered],
// optionally followed by an error. Every registered connector is built when cache is, so a constructor only keeps its
// inputs; a connector does its work in [Connector.Open] and [Store.Close], never in lifecycle hooks, which would run
// for connectors the mode doesn't select too. anns are applied to constructor after [ProvideConnector]'s own [fx.As]
// and result tag, for its inputs: [fx.ParamTags] to take a tagged dependency, or [fx.From]. One that repeats what
// [ProvideConnector] sets, by converting or tagging the result, fails startup with fx's error. An invalid name fails
// startup with [ErrInvalidName], and a name registered twice with [ErrDuplicateConnector].
func ProvideConnector(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if !plain(name) {
		return fx.Error(fmt.Errorf("%w: %q", ErrInvalidName, name))
	}

	return fx.Module(
		"cache",
		fx.Provide(fx.Private, fx.Annotate(
			constructor,
			append([]fx.Annotation{fx.As(new(Connector)), fx.ResultTags(builtConnector)}, anns...)...,
		)),
		fx.Provide(fx.Annotate(func(p registrationParams) registration {
			return registration{name: name, connector: p.Connector}
		}, fx.ResultTags(ConnectorGroup))),
	)
}

// selectConnectors returns the connector registered under p.Config.Mode and, when it's [Layered], the connector its
// [Layered.Under] names, or nil. It fails with [ErrDuplicateConnector] for the first name, in sorted order, registered
// twice, with [ErrUnknownMode] when no connector has the mode's name or the name beneath it, and with
// [ErrLayeredUnder] when the connector beneath is itself [Layered].
func selectConnectors(p selectParams) (Connector, Connector, error) {
	names := make([]string, 0, len(p.Connectors))

	for _, r := range p.Connectors {
		names = append(names, r.name)
	}

	slices.Sort(names)

	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return nil, nil, fmt.Errorf("%w: %q", ErrDuplicateConnector, names[i])
		}
	}

	selected, ok := find(p.Connectors, p.Config.Mode)

	if !ok {
		return nil, nil, fmt.Errorf("%w: %q, registered: %s", ErrUnknownMode, p.Config.Mode, strings.Join(names, ", "))
	}

	layered, ok := selected.(Layered)

	if !ok {
		return selected, nil, nil
	}

	under, ok := find(p.Connectors, layered.Under())

	if !ok {
		return nil, nil, fmt.Errorf("%w: %q beneath %q, registered: %s",
			ErrUnknownMode, layered.Under(), p.Config.Mode, strings.Join(names, ", "))
	}

	if _, nested := under.(Layered); nested {
		return nil, nil, fmt.Errorf("%w: %q beneath %q", ErrLayeredUnder, layered.Under(), p.Config.Mode)
	}

	return selected, under, nil
}

// find returns the connector registered under name.
func find(registrations []registration, name string) (Connector, bool) {
	for _, r := range registrations {
		if r.name == name {
			return r.connector, true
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
