package cache

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
)

// CachesParams is [NewCaches]' input.
type CachesParams struct {
	fx.In

	// Lifecycle opens the instances in use when the app starts and closes them when the app stops.
	Lifecycle fx.Lifecycle

	// Stores are the declared instances, registered with [ProvideStore] and [ProvideStores].
	Stores []NamedStore `group:"cache:store"`

	// Logger, TracerProvider and MeterProvider are each cache's, as in [Params], with the cache's instance name added as
	// cache.store to its warn logs and counts.
	Logger         *slog.Logger         `optional:"true"`
	TracerProvider trace.TracerProvider `optional:"true"`
	MeterProvider  metric.MeterProvider `optional:"true"`
}

// Caches hands out a [*Cache] per declared instance, by the instance's name, and owns the instances: each one a cache
// uses, directly or beneath a [Layered] one, opens once when the app starts and closes once when it stops, after every
// cache over it has stopped. It's safe for concurrent use.
type Caches struct {
	// stores holds the declared instances by lowercased name; declared holds their names as declared, sorted.
	stores   map[string]NamedStore
	declared []string

	logger *slog.Logger
	tp     trace.TracerProvider
	mp     metric.MeterProvider

	// mu guards running, the caches handed out, in the order they were first asked for, and the instances opened in
	// the current run, in the order they opened. It's never held across a store call or a cache's drain, so a loader
	// asking for a cache while the app starts or stops doesn't wait on them.
	mu      sync.Mutex
	running bool
	caches  map[string]*Cache
	order   []handed
	opened  []NamedStore
}

// handed is a cache [Caches] handed out, with its instance and, when that's [Layered], the instance beneath it.
type handed struct {
	cache *Cache
	store NamedStore
	under *NamedStore
}

// NewCaches returns the [Caches] over p.Stores, opening nothing until the app starts. It fails with [ErrInvalidName]
// for an instance name that isn't plain, and with [ErrDuplicateStore] for the first name, in sorted order, declared
// twice, ignoring case.
func NewCaches(p CachesParams) (*Caches, error) {
	c := &Caches{
		stores: make(map[string]NamedStore, len(p.Stores)),
		logger: p.Logger,
		tp:     p.TracerProvider,
		mp:     p.MeterProvider,
		caches: map[string]*Cache{},
	}

	for _, s := range p.Stores {
		if !plain(s.Name) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidName, s.Name)
		}

		c.declared = append(c.declared, s.Name)
	}

	slices.SortFunc(
		c.declared,
		func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) },
	)

	for i := 1; i < len(c.declared); i++ {
		if strings.EqualFold(c.declared[i], c.declared[i-1]) {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateStore, c.declared[i])
		}
	}

	for _, s := range p.Stores {
		c.stores[strings.ToLower(s.Name)] = s
	}

	p.Lifecycle.Append(fx.Hook{OnStart: c.start, OnStop: c.stop})

	return c, nil
}

// Cache returns the cache over the instance named name, ignoring case, the same one for every call with the name. Ask
// for it while the graph is built, in the constructor of what uses it, so it opens when the app starts. It fails with
// [ErrUnknownName] when no instance has the name, or a [Layered] one's [Layered.Under] names none, with
// [ErrLayeredUnder] when the instance beneath is itself [Layered], and with [ErrStarted] for a name not asked for
// before the app started, until it stops.
func (c *Caches) Cache(name string) (*Cache, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	key := strings.ToLower(name)

	if cache, ok := c.caches[key]; ok {
		return cache, nil
	}

	store, under, err := c.lookup(name)
	if err != nil {
		return nil, err
	}

	if c.running {
		return nil, fmt.Errorf("%w: %q", ErrStarted, name)
	}

	instr, err := newInstruments(c.tp, c.mp, store.Name)
	if err != nil {
		return nil, err
	}

	logger := c.logger

	if logger != nil {
		logger = logger.With(slog.String(string(storeKey), store.Name))
	}

	var beneath Store

	if under != nil {
		beneath = under.Store
	}

	cache := newCache(store.Store, beneath, logger, instr)
	c.caches[key] = cache
	c.order = append(c.order, handed{cache: cache, store: store, under: under})

	return cache, nil
}

// lookup returns the instance named name and, when it's [Layered], the instance beneath it, or nil, registering no
// cache. It fails as [Caches.Cache] does for an unknown name or a layer over a layer.
func (c *Caches) lookup(name string) (NamedStore, *NamedStore, error) {
	store, ok := c.stores[strings.ToLower(name)]

	if !ok {
		return NamedStore{}, nil, fmt.Errorf(
			"%w: %q, declared: %s",
			ErrUnknownName,
			name,
			strings.Join(c.declared, ", "),
		)
	}

	layered, ok := store.Store.(Layered)

	if !ok {
		return store, nil, nil
	}

	under, ok := c.stores[strings.ToLower(layered.Under())]

	if !ok {
		return NamedStore{}, nil, fmt.Errorf("%w: %q beneath %q, declared: %s",
			ErrUnknownName, layered.Under(), store.Name, strings.Join(c.declared, ", "))
	}

	if _, nested := under.Store.(Layered); nested {
		return NamedStore{}, nil, fmt.Errorf("%w: %q beneath %q", ErrLayeredUnder, under.Name, store.Name)
	}

	return store, &under, nil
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
func openInUse(ctx context.Context, plains []NamedStore, layers []handed) ([]NamedStore, error) {
	opened := make([]NamedStore, 0, len(plains)+len(layers))

	for _, s := range plains {
		if err := openStore(ctx, s.Name, s.Store); err != nil {
			return nil, errors.Join(err, closeAll(ctx, opened))
		}

		opened = append(opened, s)
	}

	for _, l := range layers {
		layer, _ := l.store.Store.(Layered) // A cache with an instance beneath has a Layered one.

		if err := openOver(ctx, l.store.Name, layer, l.under.Store); err != nil {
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
func closeAll(ctx context.Context, stores []NamedStore) error {
	errs := make([]error, 0, len(stores))

	for _, s := range slices.Backward(stores) {
		errs = append(errs, closeStore(ctx, s.Store))
	}

	return errors.Join(errs...)
}

// inUse returns the plain instances and the layered caches' records, each instance once, in the order the caches
// were asked for; a layer's instance beneath is among the plain ones.
func (c *Caches) inUse() ([]NamedStore, []handed) {
	var (
		plains []NamedStore
		layers []handed
	)

	seen := map[string]bool{}
	first := func(s NamedStore) bool {
		key := strings.ToLower(s.Name)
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
