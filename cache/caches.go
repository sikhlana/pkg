package cache

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
)

// cachesParams is the input of [Caches]' constructor.
type cachesParams struct {
	fx.In

	// Lifecycle opens the instances in use when the app starts and closes them when the app stops.
	Lifecycle fx.Lifecycle

	// Stores are the stores registered with [ProvideStore] and [ProvidePinnedStore].
	Stores []storeRegistration `group:"cache:store::registered"`

	// Instances are the instances declared with [ProvideInstance].
	Instances []instanceDecl `group:"cache:instance::provided"`

	// Config is the app's [Config], from [ProvideConfig], or nil, every instance's entry then being empty.
	Config configSource `name:"cache:config::provided" optional:"true"`

	// Logger, TracerProvider and MeterProvider are each cache's, as in [Params], with the cache's instance name added as
	// cache.instance to its warn logs and counts.
	Logger         *slog.Logger         `optional:"true"`
	TracerProvider trace.TracerProvider `optional:"true"`
	MeterProvider  metric.MeterProvider `optional:"true"`
}

// Caches hands out a [*Cache] per declared instance, by the instance's name, and owns the instances: each one a cache
// uses, directly or beneath a [Layered] one, opens once when the app starts and closes once when it stops, after every
// cache over it has stopped. It's safe for concurrent use.
type Caches struct {
	// stores holds the declared instances by name; declared holds their names, sorted.
	stores   map[string]namedStore
	declared []string

	logger *slog.Logger
	tp     trace.TracerProvider
	mp     metric.MeterProvider

	// mu guards running, the caches handed out by name, every cache handed out, in the order it was first asked for,
	// and the instances opened in the current run, in the order they opened. It's never held across a store call or a
	// cache's drain, so a loader asking for a cache while the app starts or stops doesn't wait on them.
	mu      sync.Mutex
	running bool
	caches  map[string]*Cache
	order   []handed
	opened  []namedStore
}

// namedStore is an instance's store with the instance's name, or a [DefaultInstance] that replaced the declared
// default.
type namedStore struct {
	name        string
	store       Store
	replacement bool
}

// handed is a cache [Caches] handed out, with its instance and, when that's [Layered], the instance beneath it.
type handed struct {
	cache *Cache
	store namedStore
	under *namedStore
}

// newCaches returns the [Caches] over p's declared instances, each on the store its entry resolves to, built from its
// section, opening nothing until the app starts. It fails with [ErrDuplicateStore] for a store registered twice,
// [ErrDuplicateInstance] for an instance declared twice, the fxwiring sentinels for a field of the app's store sections
// that names no registered store or holds another section type, and for an instance whose store doesn't resolve,
// [ErrPinnedStore] for a pinned instance given another store, and with a factory's error.
func newCaches(p cachesParams) (*Caches, error) {
	stores, err := registered(p.Stores)
	if err != nil {
		return nil, err
	}

	instances, err := declaredInstances(p.Instances)
	if err != nil {
		return nil, err
	}

	var entries map[string]instanceEntry

	if p.Config != nil {
		entries = p.Config.entries()

		err = checkSections(storeFields(p.Config.storesType()), stores)
		if err != nil {
			return nil, err
		}
	}

	built, err := buildInstances(instances, entries, stores)
	if err != nil {
		return nil, err
	}

	return newCachesOver(p.Lifecycle, built, p.Logger, p.TracerProvider, p.MeterProvider), nil
}

// NamedStore is a declared instance's name and the store it's on, which [NewCaches] builds [Caches] over.
type NamedStore struct {
	// Name is the instance's name.
	Name string

	// Store is the instance's store, built but not opened.
	Store Store
}

// CachesParams is [NewCaches]' input, for an app that builds its [Caches] without fx.
type CachesParams struct {
	// Lifecycle opens the instances in use when the app starts and closes them when the app stops.
	Lifecycle fx.Lifecycle

	// Stores are the declared instances, each with its store.
	Stores []NamedStore

	// Logger, TracerProvider and MeterProvider are each cache's, as in [Params], with the cache's instance name added
	// as cache.instance to its warn logs and counts.
	Logger         *slog.Logger
	TracerProvider trace.TracerProvider
	MeterProvider  metric.MeterProvider
}

// NewCaches returns the [Caches] over p.Stores, each a declared instance, opening nothing until p.Lifecycle starts,
// for an app without fx; [Module] builds its own from the instances and stores the app declares. It fails with
// [ErrInvalidName] for an instance name that's empty or holds a character other than a lowercase letter, a digit, "-"
// or "_", and with [ErrDuplicateInstance] for the first name, in sorted order, given twice.
func NewCaches(p CachesParams) (*Caches, error) {
	stores := make([]namedStore, 0, len(p.Stores))

	for _, s := range p.Stores {
		if err := wiring.CheckName(s.Name); err != nil {
			return nil, err //nolint:wrapcheck // fxwiring's error names cache and the name.
		}

		stores = append(stores, namedStore{name: s.Name, store: s.Store})
	}

	names := make([]string, 0, len(stores))

	for _, s := range stores {
		names = append(names, s.name)
	}

	slices.Sort(names)

	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateInstance, names[i])
		}
	}

	return newCachesOver(p.Lifecycle, stores, p.Logger, p.TracerProvider, p.MeterProvider), nil
}

// newCachesOver returns the [Caches] over stores, each a declared instance, opening nothing until the app starts.
func newCachesOver(
	lc fx.Lifecycle,
	stores []namedStore,
	logger *slog.Logger,
	tp trace.TracerProvider,
	mp metric.MeterProvider,
) *Caches {
	c := &Caches{
		stores: make(map[string]namedStore, len(stores)),
		logger: logger,
		tp:     tp,
		mp:     mp,
		caches: map[string]*Cache{},
	}

	for _, s := range stores {
		c.stores[s.name] = s
		c.declared = append(c.declared, s.name)
	}

	slices.Sort(c.declared)

	lc.Append(fx.Hook{OnStart: c.start, OnStop: c.stop})

	return c
}

// registered returns the registered stores by name, failing with [ErrDuplicateStore] for the first name, in sorted
// order, registered twice.
func registered(regs []storeRegistration) (map[string]storeRegistration, error) {
	stores := make(map[string]storeRegistration, len(regs))

	slices.SortFunc(regs, func(a, b storeRegistration) int { return strings.Compare(a.name, b.name) })

	for _, r := range regs {
		if _, taken := stores[r.name]; taken {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateStore, r.name)
		}

		stores[r.name] = r
	}

	return stores, nil
}

// declaredInstances returns the declared instances, sorted by name, failing with [ErrDuplicateInstance] for the first
// name, in sorted order, declared twice.
func declaredInstances(decls []instanceDecl) ([]instanceDecl, error) {
	decls = slices.SortedFunc(
		slices.Values(decls),
		func(a, b instanceDecl) int { return strings.Compare(a.name, b.name) },
	)

	for i := 1; i < len(decls); i++ {
		if decls[i].name == decls[i-1].name {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateInstance, decls[i].name)
		}
	}

	return decls, nil
}

// checkSections fails with [ErrUndeclared] for a field of the app's store sections whose key names no registered
// store, and with [ErrInvalidBuild] for one whose type isn't the section type its store takes, the errors joined.
func checkSections(fields []sectionField, stores map[string]storeRegistration) error {
	var errs []error

	for _, f := range fields {
		r, ok := stores[f.store]

		switch {
		case !ok:
			errs = append(errs, fmt.Errorf("%w: cache: store section %s, field %s, names no registered store; %s",
				ErrUndeclared, f.store, f.name, registeredList(stores)))
		case f.typ != r.section:
			errs = append(errs, fmt.Errorf("%w: cache: store section %s, field %s, is %v, but store %s takes %v",
				ErrInvalidBuild, f.store, f.name, f.typ, r.name, r.section))
		}
	}

	return errors.Join(errs...)
}

// buildInstances resolves each declared instance's store and builds the instance on it, from its entry's section for
// that store, or the zero section, joining the failures.
func buildInstances(
	instances []instanceDecl,
	entries map[string]instanceEntry,
	stores map[string]storeRegistration,
) ([]namedStore, error) {
	var choices []string

	for name, r := range stores {
		if !r.pinned {
			choices = append(choices, name)
		}
	}

	built := make([]namedStore, 0, len(instances))

	var errs []error

	for _, d := range instances {
		entry := entries[d.name]

		r, err := resolveStore(d, entry.store, choices, stores)
		if err != nil {
			errs = append(errs, err)

			continue
		}

		section, ok := entry.sections[r.name]

		if !ok {
			section = reflect.Zero(r.section)
		}

		store, err := r.build(d.name, section)
		if err != nil {
			errs = append(errs, err)

			continue
		}

		built = append(built, namedStore{name: d.name, store: store})
	}

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	return built, nil
}

// resolveStore returns the store the instance d uses: its pinned store, which given must name if set, or the one given
// resolves to among choices.
func resolveStore(
	d instanceDecl,
	given string,
	choices []string,
	stores map[string]storeRegistration,
) (storeRegistration, error) {
	if d.pin == "" {
		name, err := wiring.Choose("store", fmt.Sprintf("%s.%s.store", cacheSection, d.name), given, choices)
		if err != nil {
			return storeRegistration{}, err //nolint:wrapcheck // fxwiring's error names cache, the key and the stores.
		}

		return stores[name], nil
	}

	if given != "" && given != d.pin {
		return storeRegistration{}, fmt.Errorf("%w: cache: instance %q: %s.%s.store is %q, and it's pinned to %q",
			ErrPinnedStore, d.name, cacheSection, d.name, given, d.pin)
	}

	r, ok := stores[d.pin]

	if !ok {
		return storeRegistration{}, fmt.Errorf(
			"%w: cache: instance %q is pinned to store %q, which isn't registered; %s",
			ErrUndeclared,
			d.name,
			d.pin,
			registeredList(stores),
		)
	}

	return r, nil
}

// registeredList describes the registered stores, sorted, for an error.
func registeredList(stores map[string]storeRegistration) string {
	if len(stores) == 0 {
		return "none registered"
	}

	return "registered: " + strings.Join(slices.Sorted(maps.Keys(stores)), ", ")
}

// declaredList describes the declared instances, sorted, for an error.
func (c *Caches) declaredList() string {
	if len(c.declared) == 0 {
		return "none declared"
	}

	return "declared: " + strings.Join(c.declared, ", ")
}

// Cache returns the cache over the instance named name, matched exactly, the same one for every call with the name.
// Ask for it while the graph is built, in the constructor of what uses it, so it opens when the app starts. It fails
// with [ErrInvalidName] for a name that breaks the name rule, before its declaration is checked, with [ErrUndeclared]
// when no instance is declared under the name, or a [Layered] one's [Layered.Under] names none, with [ErrLayeredUnder]
// when the instance beneath is itself [Layered], and with [ErrStarted] for a name not asked for before the app started,
// until it stops.
func (c *Caches) Cache(name string) (*Cache, error) {
	if err := wiring.CheckName(name); err != nil {
		return nil, err //nolint:wrapcheck // fxwiring's error names cache and the name.
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if cache, ok := c.caches[name]; ok {
		return cache, nil
	}

	store, ok := c.stores[name]

	if !ok {
		return nil, fmt.Errorf("%w: cache: no instance %q is declared; %s", ErrUndeclared, name, c.declaredList())
	}

	cache, err := c.hand(store)
	if err != nil {
		return nil, err
	}

	c.caches[name] = cache

	return cache, nil
}

// cacheOver returns a new cache over s, which isn't handed out by name. It fails as [Caches.Cache] does for a layer
// over an undeclared or layered instance, and once the app has started.
func (c *Caches) cacheOver(s namedStore) (*Cache, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.hand(s)
}

// hand returns a new cache over s, recorded to open and close with the instances. c.mu is held.
func (c *Caches) hand(s namedStore) (*Cache, error) {
	under, err := c.beneath(s)
	if err != nil {
		return nil, err
	}

	if c.running {
		return nil, fmt.Errorf("%w: %q", ErrStarted, s.name)
	}

	instr, err := newInstruments(c.tp, c.mp, s.name)
	if err != nil {
		return nil, err
	}

	logger := c.logger

	if logger != nil {
		logger = logger.With(slog.String(string(instanceKey), s.name))
	}

	var beneath Store

	if under != nil {
		beneath = under.store
	}

	cache := newCache(s.store, beneath, logger, instr)
	c.order = append(c.order, handed{cache: cache, store: s, under: under})

	return cache, nil
}

// beneath returns the declared instance beneath s when s is [Layered], or nil, registering no cache. It fails with
// [ErrUndeclared] when the instance it names isn't declared, and [ErrLayeredUnder] when that's itself Layered.
func (c *Caches) beneath(s namedStore) (*namedStore, error) {
	layered, ok := s.store.(Layered)

	if !ok {
		return nil, nil //nolint:nilnil // a plain instance has nothing beneath it
	}

	under, ok := c.stores[layered.Under()]

	if !ok {
		return nil, fmt.Errorf("%w: cache: instance %q beneath %q isn't declared; %s",
			ErrUndeclared, layered.Under(), s.name, c.declaredList())
	}

	if _, nested := under.store.(Layered); nested {
		return nil, fmt.Errorf("%w: %q beneath %q", ErrLayeredUnder, under.name, s.name)
	}

	return &under, nil
}

// start opens the instances the caches use, each once, the plain ones before the layers over them, then starts every
// cache. An instance failing to open closes, in reverse, those opened before it, since fx doesn't stop a hook whose
// start failed.
func (c *Caches) start(ctx context.Context) error {
	c.mu.Lock()
	c.running = true
	order := slices.Clone(c.order)
	plains, layers := c.inUse()
	c.mu.Unlock()

	opened, err := openInUse(ctx, plains, layers)
	if err != nil {
		c.mu.Lock()
		c.running = false
		c.mu.Unlock()

		return err
	}

	c.mu.Lock()
	c.opened = opened
	c.mu.Unlock()

	for _, h := range order {
		h.cache.start()
	}

	return nil
}

// openInUse opens plains, then each layer over its instance, returning them in the order they opened. One failing to
// open closes, in reverse, those opened before it.
func openInUse(ctx context.Context, plains []namedStore, layers []handed) ([]namedStore, error) {
	opened := make([]namedStore, 0, len(plains)+len(layers))

	for _, s := range plains {
		if err := openStore(ctx, s.name, s.store); err != nil {
			return nil, errors.Join(err, closeAll(ctx, opened))
		}

		opened = append(opened, s)
	}

	for _, l := range layers {
		layer, _ := l.store.store.(Layered) // A cache with an instance beneath has a Layered one.

		if err := openOver(ctx, l.store.name, layer, l.under.store); err != nil {
			return nil, errors.Join(err, closeAll(ctx, opened))
		}

		opened = append(opened, l.store)
	}

	return opened, nil
}

// stop stops every cache, cancelling every one's loads and refreshes, then waiting for them, then closes the instances opened, the
// layers before the plain instances beneath them. Asking for a new name fails with [ErrStarted] until it returns.
func (c *Caches) stop(ctx context.Context) error {
	c.mu.Lock()
	order, opened := slices.Clone(c.order), c.opened
	c.opened = nil
	c.mu.Unlock()

	// Every cache is cancelled before any is waited for, so one whose loader ignores cancellation can't leave the
	// others' work running until the deadline.
	started := make([]*Cache, 0, len(order))

	for _, h := range order {
		if h.cache.cancel() {
			started = append(started, h.cache)
		}
	}

	errs := make([]error, 0, len(started)+1)

	for _, cache := range started {
		errs = append(errs, cache.drain(ctx))
	}

	errs = append(errs, closeAll(ctx, opened))

	c.mu.Lock()
	c.running = false
	c.mu.Unlock()

	return errors.Join(errs...)
}

// closeAll closes stores in reverse.
func closeAll(ctx context.Context, stores []namedStore) error {
	errs := make([]error, 0, len(stores))

	for _, s := range slices.Backward(stores) {
		errs = append(errs, closeStore(ctx, s.store))
	}

	return errors.Join(errs...)
}

// inUse returns the plain instances and the layered caches' records, each instance once, in the order the caches
// were asked for; a layer's instance beneath is among the plain ones.
func (c *Caches) inUse() ([]namedStore, []handed) {
	var (
		plains []namedStore
		layers []handed
	)

	// A replacement default shares no store with the declared instance of its name, so it's kept apart.
	type instance struct {
		name        string
		replacement bool
	}

	seen := map[instance]bool{}
	first := func(s namedStore) bool {
		key := instance{name: s.name, replacement: s.replacement}
		ok := !seen[key]
		seen[key] = true

		return ok
	}

	for _, h := range c.order {
		if h.under == nil {
			if first(h.store) {
				plains = append(plains, h.store)
			}

			continue
		}

		if first(*h.under) {
			plains = append(plains, *h.under)
		}

		if first(h.store) {
			layers = append(layers, h)
		}
	}

	return plains, layers
}
