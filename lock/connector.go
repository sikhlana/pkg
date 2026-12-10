package lock

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.uber.org/fx"
)

//go:generate mockgen -typed -destination=mock_store_test.go -package=lock_test . Connector,Store

// ConnectorGroup is the fx group tag connectors are registered in. [ProvideConnector] registers into it, under the name
// [Config.Mode] selects a connector by.
const ConnectorGroup = `group:"lock:connector"`

// builtConnector names a [ProvideConnector] constructor's result inside the private module that pairs it with its name,
// and selectedConnector names the connector [Config.Mode] selects, which the [Locker] takes.
const (
	builtConnector    = `name:"lock:connector::built"`
	selectedConnector = `name:"lock:connector::selected"`
)

// localMode is the name the local connector is registered under.
const localMode = "local"

// Connector opens a lock store. Building a [Connector] opens nothing: clients are built and connections dialled in
// [Connector.Open], so a connector the mode doesn't select costs nothing.
type Connector interface {
	// Open opens the store, proving it reachable within ctx, not only building a client. The [Locker] calls it once,
	// when the app starts; an error fails startup.
	Open(ctx context.Context) (Store, error)
}

// Store keeps leases on names: three atomic, owner-checked operations and [Store.Close]. Each returns false with a nil
// error for "not yours" or "not free", and an error when the outcome is unknown; the [Locker] never reads an error as
// success. Expiry follows the store's own clock. The [Locker] checks names, owners and TTLs before calling a [Store],
// so a [Store] only sees valid input. Its methods are called concurrently.
type Store interface {
	// Acquire takes name for owner, for ttl, when nobody holds it or its holder's lease has expired. Taking a name
	// owner already holds succeeds and resets its TTL, so retrying an acquire whose reply was lost is safe.
	Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error)

	// Refresh resets name's lease to ttl from now while owner holds it. It never takes back an expired or free name.
	Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error)

	// Release frees name while owner holds it.
	Release(ctx context.Context, name, owner string) (bool, error)

	// Close releases what [Connector.Open] acquired. The [Locker] calls it once, when the app stops.
	Close(ctx context.Context) error
}

// registration is a member of [ConnectorGroup]: a connector with the name it was registered under.
type registration struct {
	name      string
	connector Connector
}

// registrationParams is the input of the adapter [ProvideConnector] registers to pair a built connector with its name.
type registrationParams struct {
	fx.In

	Connector Connector `name:"lock:connector::built"`
}

// selectParams is the input of the selection [Module] runs.
type selectParams struct {
	fx.In

	Config     Config
	Connectors []registration `group:"lock:connector"`
}

// ProvideConnector registers the connector constructor builds from the graph under name, for [Config.Mode] to select.
// constructor can take any parameters fx can supply, and returns any type that implements [Connector], optionally
// followed by an error. Every registered connector is built when lock is, so a constructor only keeps its inputs; a
// connector does its work in [Connector.Open] and [Store.Close], never in lifecycle hooks, which would run for
// connectors the mode doesn't select too. anns are applied to constructor after [ProvideConnector]'s own [fx.As] and
// result tag, for its inputs: [fx.ParamTags] to take a tagged dependency, or [fx.From]. One that repeats what
// [ProvideConnector] sets, by converting or tagging the result, fails startup with fx's error. An invalid name fails
// startup with [ErrInvalidName], and a name registered twice with [ErrDuplicateConnector].
func ProvideConnector(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if !plain(name) {
		return fx.Error(fmt.Errorf("%w: %q", ErrInvalidName, name))
	}

	return fx.Module(
		"lock",
		fx.Provide(fx.Private, fx.Annotate(
			constructor,
			append([]fx.Annotation{fx.As(new(Connector)), fx.ResultTags(builtConnector)}, anns...)...,
		)),
		fx.Provide(fx.Annotate(func(p registrationParams) registration {
			return registration{name: name, connector: p.Connector}
		}, fx.ResultTags(ConnectorGroup))),
	)
}

// selectConnector returns the connector registered under p.Config.Mode. It fails with [ErrDuplicateConnector] for the
// first name, in sorted order, registered twice, and with [ErrUnknownMode] when no connector has the mode's name.
func selectConnector(p selectParams) (Connector, error) {
	names := make([]string, 0, len(p.Connectors))

	for _, r := range p.Connectors {
		names = append(names, r.name)
	}

	slices.Sort(names)

	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateConnector, names[i])
		}
	}

	for _, r := range p.Connectors {
		if r.name == p.Config.Mode {
			return r.connector, nil
		}
	}

	return nil, fmt.Errorf("%w: %q, registered: %s", ErrUnknownMode, p.Config.Mode, strings.Join(names, ", "))
}

// plain reports whether s is non-empty and holds only ASCII letters, digits, "-", "_" and ".".
func plain(s string) bool {
	if s == "" {
		return false
	}

	for _, r := range s {
		if !plainRune(r) {
			return false
		}
	}

	return true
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
