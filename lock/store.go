package lock

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.uber.org/fx"
)

//go:generate mockgen -typed -destination=mock_store_test.go -package=lock_test . Store

// StoreGroup is the fx group tag stores are registered in. [ProvideStore] registers into it, under the name
// [Config.Mode] selects a store by.
const StoreGroup = `group:"lock:store"`

// builtStore names a [ProvideStore] constructor's result inside the private module that pairs it with its name, and
// selectedStore names the store [Config.Mode] selects, which the [Locker] takes.
const (
	builtStore    = `name:"lock:store::built"`
	selectedStore = `name:"lock:store::selected"`
)

// storeKind is the kind of name a store is registered under, which [Config.Mode] chooses among.
const storeKind = "store"

// Store keeps leases on names: three atomic, owner-checked operations, opened by [Store.Open] and closed by
// [Store.Close]. Building a [Store] opens nothing: clients are built and connections dialled in [Store.Open], so a
// store the mode doesn't select costs nothing. Each operation returns false with a nil error for "not yours" or "not
// free", and an error when the outcome is unknown; the [Locker] never reads an error as success. Expiry follows the
// store's own clock. The [Locker] checks names, owners and TTLs before calling a [Store], so a [Store] only sees
// valid input, and starts no new operation before [Store.Open] succeeds or once its stop begins. An operation already
// in flight when the stop begins, such as a run's keep-alive refresh or its final release, may still reach the store
// during or after [Store.Close]; such a call must never panic or race, and may return an error or a harmless
// success. Its operations are called concurrently.
type Store interface {
	// Open opens the store, proving it reachable within ctx, not only building a client. The [Locker] calls it when
	// the app starts; an error fails startup, and the [Locker] doesn't call [Store.Close] after one, so a failed Open
	// releases what it acquired. It may be called again after [Store.Close], when the app starts again, and must then
	// reopen the store cleanly.
	Open(ctx context.Context) error

	// Acquire takes name for owner, for ttl, when nobody holds it or its holder's lease has expired. Taking a name
	// owner already holds succeeds and resets its TTL, so retrying an acquire whose reply was lost is safe.
	Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error)

	// Refresh resets name's lease to ttl from now while owner holds it. It never takes back an expired or free name.
	Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error)

	// Release frees name while owner holds it.
	Release(ctx context.Context, name, owner string) (bool, error)

	// Close releases what [Store.Open] acquired. The [Locker] calls it once, when the app stops.
	Close(ctx context.Context) error
}

// registration is a member of [StoreGroup]: a store with the name it was registered under.
type registration struct {
	name  string
	store Store
}

// registrationParams is the input of the adapter [ProvideStore] registers to pair a built store with its name.
type registrationParams struct {
	fx.In

	Store Store `name:"lock:store::built"`
}

// selectParams is the input of the selection [Module] runs.
type selectParams struct {
	fx.In

	Config Config
	Stores []registration `group:"lock:store"`
}

// ProvideStore registers the store constructor builds from the graph under name, for [Config.Mode] to select.
// constructor can take any parameters fx can supply, and returns any type that implements [Store], optionally followed
// by an error. Every registered store is built when lock is, so a constructor only keeps its inputs; a store does its
// work in [Store.Open] and [Store.Close], never in lifecycle hooks, which would run for stores the mode doesn't select
// too. anns are applied to constructor after [ProvideStore]'s own [fx.As] and result tag, for its inputs:
// [fx.ParamTags] to take a tagged dependency, or [fx.From]. One that repeats what [ProvideStore] sets, by converting or
// tagging the result, fails startup with fx's error. A name that's empty or holds a character other than a lowercase
// letter, a digit, "-" or "_" fails startup with [ErrInvalidName], and a name registered twice with
// [ErrDuplicateStore].
func ProvideStore(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if err := wiring.CheckName(name); err != nil {
		return fx.Error(err)
	}

	return wiring.Module(
		fx.Provide(fx.Private, fx.Annotate(
			constructor,
			append([]fx.Annotation{fx.As(new(Store)), fx.ResultTags(builtStore)}, anns...)...,
		)),
		fx.Provide(fx.Annotate(func(p registrationParams) registration {
			return registration{name: name, store: p.Store}
		}, fx.ResultTags(StoreGroup))),
	)
}

// selectStore returns the store [Config.Mode] chooses among the registered ones, or the only one when it's unset. It
// fails with [ErrDuplicateStore] for the first name, in sorted order, registered twice, and otherwise as
// [fxwiring.Wiring.Choose] does: [ErrNothingDeclared], [ErrChoiceRequired] or [ErrUndeclared], naming the registered
// stores.
func selectStore(p selectParams) (Store, error) {
	names := make([]string, 0, len(p.Stores))

	for _, r := range p.Stores {
		names = append(names, r.name)
	}

	slices.Sort(names)

	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateStore, names[i])
		}
	}

	mode, err := wiring.Choose(storeKind, "mode", p.Config.Mode, names)
	if err != nil {
		return nil, err
	}

	i := slices.IndexFunc(p.Stores, func(r registration) bool { return r.name == mode })

	return p.Stores[i].store, nil
}

// plainRune reports whether r is an ASCII letter, a digit, "-", "_" or ".".
func plainRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		return true
	default:
		return false
	}
}
