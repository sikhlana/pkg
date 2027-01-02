// Package dialer gives an app's clients named ways out of the process, which its operator defines: directly, or through
// whatever a [Backend] brings, such as an SSH server, a proxy or a VPN. [Dialers] hands out a [*Dialer] by name, and a
// client dials through it in place of a [net.Dialer].
package dialer

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// dialersParams is the input of [Dialers]' constructor under fx.
type dialersParams struct {
	fx.In

	// Lifecycle opens the dialers in use when the app starts and closes them when the app stops.
	Lifecycle fx.Lifecycle

	// Backends are the backends registered with [ProvideBackend].
	Backends []fxwiring.Factory[Backend] `group:"dialer:backend::registered"`

	// Config is the app's [Config], from [ProvideConfig], or nil, the app then having no dialers.
	Config configSource `name:"dialer:config::provided" optional:"true"`
}

// Dialers hands out the operator's dialers by name, and owns their backends: each is built when something first asks
// for its dialer, proved to work as the app starts when that was before, and closed once as the app stops. It's safe
// for concurrent use.
type Dialers struct {
	// entries holds the dialers by name; names holds their names, sorted.
	entries map[string]*entry
	names   []string

	// unconfigured is whether no [Config] was given, for the error of a dialer that isn't there.
	unconfigured bool

	// mu guards closed and every entry's backend and dialer. It's never held while a backend opens, dials or closes.
	mu     sync.Mutex
	closed bool
}

// entry is a dialer the operator defined.
type entry struct {
	name string

	// build builds the dialer's backend, and isn't called for an entry that has one.
	build func() (Backend, error)

	// backend is nil until it's built, and dialer until something asks for it.
	backend Backend
	dialer  *Dialer
}

// Dialer is one of the operator's dialers, which [Dialers.Dialer] hands out. It's safe for concurrent use.
type Dialer struct {
	name    string
	backend Backend
	dialers *Dialers
}

// Params is [New]'s input, for an app that builds its [Dialers] without fx.
type Params struct {
	// Lifecycle opens the dialers in use when it starts, and closes every backend when it stops.
	Lifecycle fx.Lifecycle

	// Backends are the dialers' backends, by the dialers' names, each built and not opened.
	Backends map[string]Backend
}

// New returns the [Dialers] over p.Backends, opening nothing until p.Lifecycle starts, for an app without fx; [Module]
// builds its own from the operator's config. It closes each backend it's given when p.Lifecycle stops, one nothing
// asked for included. It fails with [ErrInvalidName] for each name that breaks the name rule.
func New(p Params) (*Dialers, error) {
	entries := make([]*entry, 0, len(p.Backends))

	var errs []error

	for _, name := range slices.Sorted(maps.Keys(p.Backends)) {
		if err := wiring.CheckName(name); err != nil {
			errs = append(errs, err)

			continue
		}

		entries = append(entries, &entry{name: name, backend: p.Backends[name]})
	}

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	return newDialersOver(p.Lifecycle, entries), nil
}

// newDialers returns the [Dialers] over the entries of p.Config, the app's [Config], each on the backend it resolves
// to, building none. It fails with [ErrDuplicateBackend] for a backend registered twice, with fxwiring's sentinels for
// a field of the app's backend sections that names no registered backend or holds another section type, and then with
// each entry's invalid name or backend that resolves to none, joined.
func newDialers(p dialersParams) (*Dialers, error) {
	var (
		configured map[string]entryConfig
		sections   []fxwiring.Section
	)

	if p.Config != nil {
		configured, sections = p.Config.entries(), p.Config.appSections()
	}

	registered, err := backends.Index(p.Backends, sections)
	if err != nil {
		return nil, err //nolint:wrapcheck // fxwiring's error names dialer, and the backend or the section.
	}

	entries, err := resolveEntries(configured, registered)
	if err != nil {
		return nil, err
	}

	d := newDialersOver(p.Lifecycle, entries)
	d.unconfigured = p.Config == nil

	return d, nil
}

// resolveEntries returns the configured entries, sorted by name, each to be built on the backend it resolves to
// among registered, joining the failures.
func resolveEntries(
	configured map[string]entryConfig,
	registered map[string]fxwiring.Factory[Backend],
) ([]*entry, error) {
	choices := slices.Collect(maps.Keys(registered))
	entries := make([]*entry, 0, len(configured))

	var errs []error

	for _, name := range slices.Sorted(maps.Keys(configured)) {
		backend, err := resolveBackend(name, configured[name].backend, choices)
		if err != nil {
			errs = append(errs, err)

			continue
		}

		entries = append(entries, &entry{name: name, build: func() (Backend, error) {
			return build(registered[backend], name, backend, configured[name].sections)
		}})
	}

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	return entries, nil
}

// build builds the backend of the dialer name with factory, which choice names, from the entry's sections, reporting what
// it finds wrong with its own under the keys the operator wrote.
func build(
	factory fxwiring.Factory[Backend],
	name, choice string,
	sections []fxwiring.Section,
) (Backend, error) {
	backend, err := factory.Build(name, sections)
	if err != nil {
		return nil, configvalidator.UnderKey(err, dialersSection, name, choice)
	}

	return backend, nil
}

// resolveBackend returns the backend the dialer name is on: the one given names among choices, or the only one. It fails
// with [ErrInvalidName] for a name that breaks the name rule.
func resolveBackend(name, given string, choices []string) (string, error) {
	if err := wiring.CheckName(name); err != nil {
		return "", err //nolint:wrapcheck // fxwiring's error names dialer and the name.
	}

	key := dialersSection + "." + name + ".backend"

	return wiring.Choose(backendKind, key, given, choices) //nolint:wrapcheck // as above.
}

// newDialersOver returns the [Dialers] over entries, sorted by name.
func newDialersOver(lc fx.Lifecycle, entries []*entry) *Dialers {
	d := &Dialers{entries: make(map[string]*entry, len(entries)), names: make([]string, 0, len(entries))}

	for _, e := range entries {
		d.entries[e.name] = e
		d.names = append(d.names, e.name)
	}

	lc.Append(fx.StartStopHook(d.start, d.stop))

	return d
}

// Dialer returns the dialer named name, the same one for every call with the name, building its backend the first time.
// It opens nothing: the first dial connects. Ask for it while the app is built, in the constructor of what uses it, so
// that the dialer is proved to work as the app starts and outlives its user as the app stops; one asked for later is
// proved by its first dial.
//
// It fails with [ErrUnknownDialer] for a name no entry defines, and on a nil *Dialers, which is what a client gets in an
// app that doesn't list [Module], or whose backends can't be built for want of an input of theirs, so a client needs no
// check of its own; with each problem the backend finds in the entry's section, under its key; and with [ErrClosed] once
// the app has stopped, for a dialer nothing had asked for.
func (d *Dialers) Dialer(name string) (*Dialer, error) {
	if d == nil {
		return nil, fmt.Errorf(
			"%w: %q; no Dialers to ask: the app doesn't list dialer.Module, or something one of its "+
				"backends needs isn't provided",
			ErrUnknownDialer,
			name,
		)
	}

	e, ok := d.entries[name]

	if !ok {
		return nil, fmt.Errorf("%w: %q; %s", ErrUnknownDialer, name, d.list())
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if e.dialer != nil {
		return e.dialer, nil
	}

	if d.closed {
		return nil, fmt.Errorf("%w: %q", ErrClosed, name)
	}

	if e.backend == nil {
		backend, err := e.build()
		if err != nil {
			return nil, err
		}

		e.backend = backend
	}

	e.dialer = &Dialer{name: name, backend: e.backend, dialers: d}

	return e.dialer, nil
}

// list describes the dialers there are, or why there may be none, for an error.
func (d *Dialers) list() string {
	switch {
	case d.unconfigured:
		return "no Config reached dialer: the app doesn't list dialer.ProvideConfig, or something its constructor needs " +
			"isn't provided"
	case len(d.names) == 0:
		return "none defined"
	default:
		return "defined: " + strings.Join(d.names, ", ")
	}
}

// start opens every dialer asked for so far, all at once. When one fails it closes them all before it returns, since fx
// doesn't stop a hook whose start failed.
func (d *Dialers) start(ctx context.Context) error {
	d.mu.Lock()
	closed := d.closed
	inUse := d.having(func(e *entry) bool { return e.dialer != nil })
	d.mu.Unlock()

	if closed && len(inUse) > 0 {
		return ErrClosed
	}

	if err := openAll(ctx, inUse); err != nil {
		return errors.Join(err, d.stop(ctx))
	}

	return nil
}

// stop closes every backend built, all at once, once. Every dial fails from then on.
func (d *Dialers) stop(ctx context.Context) error {
	d.mu.Lock()

	if d.closed {
		d.mu.Unlock()

		return nil
	}

	d.closed = true
	built := d.having(func(e *entry) bool { return e.backend != nil })
	d.mu.Unlock()

	return closeAll(ctx, built)
}

// having returns the entries that match, sorted by name. d.mu is held.
func (d *Dialers) having(match func(*entry) bool) []*entry {
	var found []*entry

	for _, name := range d.names {
		if e := d.entries[name]; match(e) {
			found = append(found, e)
		}
	}

	return found
}

// openAll opens the backends of entries at once, each within ctx, and returns the first failure, which ends the others'
// attempts.
func openAll(ctx context.Context, entries []*entry) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		opening sync.WaitGroup
		once    sync.Once
		first   error
	)

	for _, e := range entries {
		opening.Go(func() {
			if err := e.backend.Open(ctx); err != nil {
				once.Do(func() {
					first = fmt.Errorf("opening dialer %s: %w", e.name, err)

					cancel()
				})
			}
		})
	}

	opening.Wait()

	return first
}

// closeAll closes the backends of entries at once, each within ctx, joining the failures.
func closeAll(ctx context.Context, entries []*entry) error {
	errs := make([]error, len(entries))

	var closing sync.WaitGroup

	for i, e := range entries {
		closing.Go(func() {
			if err := e.backend.Close(ctx); err != nil {
				errs[i] = fmt.Errorf("closing dialer %s: %w", e.name, err)
			}
		})
	}

	closing.Wait()

	return errors.Join(errs...)
}

// isClosed reports whether the dialers have closed.
func (d *Dialers) isClosed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.closed
}

// DialContext connects to addr through the dialer, connecting the dialer itself first when it has to, and returns the
// backend's connection as it is. Host names are resolved on the dialer's far side. It can be called before the app has
// started.
//
// A failure is a [*net.OpError] whose operation is dial, as a failed direct dial's is, naming addr and the dialer. It's
// a timeout when the backend's error was one, and matches that error, and ctx's once ctx has ended. Once the app has
// stopped it matches [ErrClosed].
func (d *Dialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if d.dialers.isClosed() {
		return nil, d.failed(ctx, network, addr, ErrClosed)
	}

	conn, err := d.backend.DialContext(ctx, network, addr)
	if err != nil {
		return nil, d.failed(ctx, network, addr, err)
	}

	return conn, nil
}

// failed returns the error of a dial through d that failed with err.
func (d *Dialer) failed(ctx context.Context, network, addr string, err error) error {
	if ended := ctx.Err(); ended != nil && !errors.Is(err, ended) {
		err = fmt.Errorf("%w: %w", ended, err)
	}

	return &net.OpError{
		Op:   "dial",
		Net:  network,
		Addr: address{network: network, addr: addr},
		Err:  &dialError{dialer: d.name, err: err},
	}
}

// address is the address of a failed dial, as the dial gave it.
type address struct{ network, addr string }

// Network returns the dial's network.
func (a address) Network() string { return a.network }

// String returns the dial's address.
func (a address) String() string { return a.addr }
