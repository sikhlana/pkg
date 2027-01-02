package lock

import (
	"context"
	"maps"
	"slices"
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

//go:generate mockgen -typed -destination=mock_store_test.go -package=lock_test . Store

// storeKind is the kind of name a store is registered under, in errors.
const storeKind = "store"

// pickedStore names the store the app's [Config] picks, which the [Locker] takes, and replacedStore the one
// [ReplaceStore] puts in its place.
const (
	pickedStore   = `name:"lock:store::picked"`
	replacedStore = `name:"lock:store::replaced"`
)

// stores registers what the app's locks are kept in, in the group group:"lock:store::registered".
var stores = fxwiring.FactoriesOf[Store](wiring, storeKind, ErrDuplicateStore).Unnamed()

// Store keeps leases on names: three atomic, owner-checked operations, opened by [Store.Open] and closed by
// [Store.Close]. Building a [Store] opens nothing: clients are built and connections dialled in [Store.Open], so a
// store that isn't in use costs nothing. Each operation returns false with a nil error for "not yours" or "not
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

// ProvideStore registers the store name, which [Config.Store] may then pick. constructor can take anything fx can supply,
// and returns a factory, optionally followed by an error: a func taking the section the app's [Config] holds under name,
// of the store's own section type, and returning the store, any type implementing [Store], optionally followed by an
// error. The factory checks its section, and runs once, only when the store is picked and something uses the [Locker],
// given a zero section when the Config names none for it. A problem it returns fails startup under the section's key, so
// it returns configvalidator's errors as they are. It opens nothing, which [Store.Open] does.
//
// anns are applied to constructor after ProvideStore's own, and are for its inputs: [fx.ParamTags] to take a tagged
// dependency, or [fx.From]; one that tags the result fails startup with fx's error. An invalid name fails startup with
// [ErrInvalidName], a name registered twice with [ErrDuplicateStore], and a constructor of another shape with
// [ErrInvalidBuild].
func ProvideStore(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return stores.Provide(name, constructor, anns...)
}

// ReplaceStore puts s in place of the app's store, for a test's double: the app's [Config] then picks nothing, none of
// its sections is checked and none of its stores is built, so a test needs no config for them. Nor need the stores the
// Config's sections name be listed, so a test can leave their modules out. The [Locker] opens and closes s as it would the
// app's own. Replacing the store twice fails startup with fx's error.
func ReplaceStore(s Store) fx.Option {
	return fx.Supply(fx.Annotate(s, fx.As(new(Store)), fx.ResultTags(replacedStore)))
}

// pickParams is the input of [pickStore].
type pickParams struct {
	fx.In

	// Registered are the stores registered with [ProvideStore].
	Registered []fxwiring.Factory[Store] `group:"lock:store::registered"`

	// Config is the app's [Config], from [ProvideConfig], or nil, which is as good as an empty one.
	Config configSource `name:"lock:config::provided" optional:"true"`

	// Replacement is the store [ReplaceStore] gave, or nil.
	Replacement Store `name:"lock:store::replaced" optional:"true"`
}

// storeBuild builds the store the app's locks are kept in.
type storeBuild func() (Store, error)

// pickStore returns what builds the store p.Config, the app's [Config], resolves to, building nothing. It fails with
// [ErrDuplicateStore] for a store registered twice, and with fxwiring's sentinels for a field of the app's store
// sections that names no registered store or holds another section type, and for a store that doesn't resolve. With
// p.Replacement it checks nothing.
func pickStore(p pickParams) (storeBuild, error) {
	if p.Replacement != nil {
		return func() (Store, error) { return p.Replacement, nil }, nil
	}

	var (
		given    string
		sections []fxwiring.Section
	)

	if p.Config != nil {
		given, sections = p.Config.choice()
	}

	registered, err := stores.Index(p.Registered, sections)
	if err != nil {
		return nil, err
	}

	name, err := wiring.Choose(storeKind, lockSection+".store", given, slices.Collect(maps.Keys(registered)))
	if err != nil {
		return nil, err
	}

	return func() (Store, error) {
		store, problem := registered[name].Build("", sections)
		if problem != nil {
			return nil, configvalidator.UnderKey(problem, lockSection, name)
		}

		return store, nil
	}, nil
}

// buildParams is the input of [buildStore].
type buildParams struct {
	fx.In

	Build storeBuild
}

// buildStore builds the picked store, which fx asks for once something uses the [Locker].
func buildStore(p buildParams) (Store, error) {
	return p.Build()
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
