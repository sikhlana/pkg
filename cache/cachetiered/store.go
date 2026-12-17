package cachetiered

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/maphash"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/cache"
)

// Topic is the broadcast topic drops travel on. broadcast's backends already keep one service's topics apart from
// another's, so it's a constant.
const Topic = "cachetiered"

// instrumentationName names the meter the store counts failed drops through.
const instrumentationName = "go.saifmahmud.name/pkg/cache/cachetiered"

// broadcastTimeout bounds a drop's broadcast, which runs on a context detached from the caller's, so a caller leaving
// once L2 accepted a change still tells the other replicas.
const broadcastTimeout = 5 * time.Second

// stripes is how many generation counters guard L1's copies, each a stripe of keys chosen by hash, so a change to one
// key only discards the copies concurrent reads make of keys in its stripe.
const stripes = 256

// deadlineSize is how many bytes each L1 copy's deadline takes, ahead of the value.
const deadlineSize = 8

// Params is [New]'s input, a plain struct: [Module] builds one store per declared instance, and a caller building a
// store by hand fills it.
type Params struct {
	// Name is the instance name the store is declared under, which its failed-drop count and warn log carry as
	// cache.instance. Required, by cache's rule for an instance name: lowercase letters, digits, "-" and "_" only.
	Name string

	// Config is the store's section, the operator's.
	Config Config

	// Settings is the instance's developer settings: the instance beneath and the cap on a copy's lifetime.
	Settings InstanceSettings

	// Sender broadcasts drops to the service's other replicas. broadcast's Module provides it.
	Sender broadcast.Sender

	// MeterProvider counts drops that failed to broadcast on cache.tiered.drop_failures when it's set. Nil is a no-op,
	// never OpenTelemetry's global.
	MeterProvider metric.MeterProvider

	// Logger logs, at warn, a drop that failed to broadcast, once per run of such failures. Nil logs nothing.
	Logger *slog.Logger
}

// Store is the tiered cache store, a [cache.Layered] and [cache.ManyStore] one: L1, a [cache.Memory] of copies, over
// L2, the store beneath. Building it opens nothing; [Store.OpenOver] opens it over the store beneath, with an empty L1,
// each time the app starts. Its calls need a successful OpenOver first: before one, they fail and [Store.Close] does
// nothing. It's safe for concurrent use.
type Store struct {
	name         string
	cfg          Config
	settings     InstanceSettings
	sender       broadcast.Sender
	logger       *slog.Logger
	dropFailures metric.Int64Counter

	// relay hands drops to the open layers it serves: this store's alone when it's built by hand, or every tiered
	// instance's when [Module] builds them.
	relay *relay

	// failing is set while drops keep failing to broadcast, so the failure is logged once per run.
	failing atomic.Bool

	// opened is the layer the latest OpenOver opened, which the store's operations run on. It stays set once the
	// layer closes, so a call in flight when a stop began still reaches it, and it's atomic because such a call may
	// read it while the next start's OpenOver replaces it.
	opened atomic.Pointer[layer]
}

// relay hands drops, from other replicas and from this process's own changes, to the open layers over the instance a
// drop names. It's apart from the [Store], so the subscriber [Module] registers needs nothing from broadcast's graph:
// the [Store] takes broadcast's Sender, which itself takes the subscribers.
type relay struct {
	// mu guards layers, the layers open now, one per store at most.
	mu     sync.RWMutex
	layers []*layer
}

// drop is the message a change broadcasts: the keys whose copies are stale, or every key, and the name of the instance
// beneath the tiered instance that changed them. A drop naming no instance, from a replica running an earlier version,
// reaches every layer.
type drop struct {
	Keys  []string `json:"keys,omitempty"`
	All   bool     `json:"all,omitempty"`
	Under string   `json:"under,omitempty"`
}

// layer is one opening of a [Store]: its L1 over the L2 it was opened over.
type layer struct {
	store  *Store
	l1     *cache.Memory
	l2     cache.Store
	maxTTL time.Duration

	// start is the monotonic origin of the deadlines L1's copies carry.
	start time.Time

	// generations count the changes and drops of each stripe of keys, so a read that copied a value from L2 while one
	// landed on its key's stripe drops its copy rather than keep a value the change made stale. A flush bumps them all.
	generations [stripes]atomic.Uint64
	seed        maphash.Seed

	// mu orders drops' goroutines, started under its read lock, against Close, which takes it to set closed and then
	// waits for those in flight.
	mu     sync.RWMutex
	closed bool
	drops  sync.WaitGroup
}

// New returns a [Store] over p. It fails with [cache.ErrInvalidName] for an empty name or one holding a character other
// than a lowercase letter, a digit, "-" or "_", as cache refuses for an instance, and when the failed-drop counter
// can't be created.
func New(p Params) (*Store, error) {
	if err := wiring.CheckName(p.Name); err != nil {
		return nil, err //nolint:wrapcheck // fxwiring's error names cachetiered and the name.
	}

	mp := p.MeterProvider

	if mp == nil {
		mp = metricnoop.NewMeterProvider()
	}

	dropFailures, err := mp.Meter(instrumentationName).Int64Counter(
		"cache.tiered.drop_failures",
		metric.WithDescription("Number of drops of stale L1 copies that failed to broadcast."),
		metric.WithUnit("{broadcast}"),
	)
	if err != nil {
		return nil, fmt.Errorf("creating metric instruments: %w", err)
	}

	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &Store{
		name:         p.Name,
		cfg:          p.Config,
		settings:     p.Settings,
		sender:       p.Sender,
		logger:       logger,
		dropFailures: dropFailures,
		relay:        &relay{},
	}, nil
}

// Under returns [InstanceSettings].Under, the name of the instance beneath.
func (s *Store) Under() string {
	return s.settings.Under
}

// Open fails with [ErrOpenedAlone]: cache opens a [cache.Layered] store with [Store.OpenOver].
func (*Store) Open(context.Context) error {
	return ErrOpenedAlone
}

// OpenOver opens the store with an empty L1, bounded by [Config].MaxSize, over under, its L2, and makes it one of the
// layers drops naming its instance beneath, or none, reach. It batches on L2 when L2 does. Opening again after
// [Store.Close] starts over with an empty L1. Closing it never closes under.
func (s *Store) OpenOver(_ context.Context, under cache.Store) error {
	l := &layer{
		store:  s,
		l1:     cache.NewMemory(cache.MemoryConfig{MaxSize: s.cfg.MaxSize}),
		l2:     under,
		maxTTL: s.settings.maxTTL(),
		start:  time.Now(),
		seed:   maphash.MakeSeed(),
	}

	s.opened.Store(l)
	s.relay.add(l)

	return nil
}

// Get returns key's copy from L1, or reads it from L2 and copies a value it finds into L1, for the shorter of the cap
// and the lifetime L2 reports it has left. Either way the lifetime is what the value has left in L2.
func (s *Store) Get(ctx context.Context, key string) ([]byte, time.Duration, error) {
	l, err := s.layer()
	if err != nil {
		return nil, 0, err
	}

	return l.Get(ctx, key)
}

// GetMany returns each key's copy from L1, reading the rest from L2, in one call when L2 batches, and copying what it
// finds into L1.
func (s *Store) GetMany(ctx context.Context, keys []string) ([]cache.Entry, error) {
	l, err := s.layer()
	if err != nil {
		return nil, err
	}

	return l.GetMany(ctx, keys)
}

// Put stores value in L2, then drops key's copy from L1, and broadcasts a drop of key. The next read copies the value
// from L2: copying it into L1 here would let two writers in this process interleave, leaving L1 with the value whose L2
// write came first.
func (s *Store) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	l, err := s.layer()
	if err != nil {
		return err
	}

	return l.Put(ctx, key, value, ttl)
}

// PutMany stores values in L2, in one call when L2 batches, then drops their copies from L1, and broadcasts one drop
// of their keys. Given no values, it changes nothing and broadcasts nothing.
func (s *Store) PutMany(ctx context.Context, values map[string][]byte, ttl time.Duration) error {
	l, err := s.layer()
	if err != nil {
		return err
	}

	return l.PutMany(ctx, values, ttl)
}

// CompareAndSwap swaps on L2 alone, so it stays atomic across replicas, and drops key's copy. It broadcasts a drop of
// key when the swap may have written: when it swapped, or failed with an error that leaves the outcome unknown.
func (s *Store) CompareAndSwap(ctx context.Context, key string, old, value []byte, ttl time.Duration) (bool, error) {
	l, err := s.layer()
	if err != nil {
		return false, err
	}

	return l.CompareAndSwap(ctx, key, old, value, ttl)
}

// Increment increments on L2 alone, so it stays atomic across replicas, and drops key's copy. It broadcasts a drop of
// key when the increment may have written: when it found the counter, or failed with an error that leaves the outcome
// unknown, but not with [cache.ErrNotInteger] or [cache.ErrOverflow], which change nothing.
func (s *Store) Increment(ctx context.Context, key string, by int64) (int64, bool, error) {
	l, err := s.layer()
	if err != nil {
		return 0, false, err
	}

	return l.Increment(ctx, key, by)
}

// Forget removes key from L2, then drops its copy from L1, and broadcasts a drop of key.
func (s *Store) Forget(ctx context.Context, key string) error {
	l, err := s.layer()
	if err != nil {
		return err
	}

	return l.Forget(ctx, key)
}

// Flush flushes L2, then clears L1, and broadcasts a drop of every key.
func (s *Store) Flush(ctx context.Context) error {
	l, err := s.layer()
	if err != nil {
		return err
	}

	return l.Flush(ctx)
}

// Close stops drops from other replicas reaching the store and waits for its own drops in flight, each bounded by
// [broadcastTimeout], until ctx ends, returning ctx's error then. It never closes L2, which cache owns.
func (s *Store) Close(ctx context.Context) error {
	l := s.opened.Load()

	if l == nil {
		return nil
	}

	return l.Close(ctx)
}

// layer returns the layer the latest [Store.OpenOver] opened, or an error when none has.
func (s *Store) layer() (*layer, error) {
	l := s.opened.Load()

	if l == nil {
		return nil, errNotOpen
	}

	return l, nil
}

// Subscriber returns the subscriber of [Topic] that drops the open store's copies of the keys other replicas changed,
// skipping the process's own broadcasts, when a drop names the store's instance beneath, ignoring case, or none.
// Before a store opens, and once it closes, it drops nothing. [Module] registers one subscriber for every instance it
// builds; an app building the store by hand registers this one with broadcast itself. Stores built by hand don't keep
// in-process sibling layers in step: two over one instance in a process don't drop each other's copies, so list
// [Module] for that.
func (s *Store) Subscriber() broadcast.Subscriber {
	return s.relay.subscriber()
}

// subscriber returns the subscriber of [Topic] that hands drops to the open layers, skipping the process's own.
func (r *relay) subscriber() broadcast.Subscriber {
	return broadcast.NewSubscriber(Topic, r.receive, broadcast.SkipSelf())
}

// receive drops the copies d names from the open layers it reaches.
func (r *relay) receive(ctx context.Context, d drop) error {
	r.drop(context.WithoutCancel(ctx), d)

	return nil
}

// add makes l one of the open layers, in place of any earlier layer of its store.
func (r *relay) add(l *layer) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.layers = slices.DeleteFunc(r.layers, func(o *layer) bool { return o.store == l.store })
	r.layers = append(r.layers, l)
}

// remove stops drops reaching l.
func (r *relay) remove(l *layer) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.layers = slices.DeleteFunc(r.layers, func(o *layer) bool { return o == l })
}

// siblings drops the copies d names from every open layer other than l over l's instance beneath.
func (r *relay) siblings(ctx context.Context, l *layer, d drop) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, o := range r.layers {
		if o != l && strings.EqualFold(o.store.settings.Under, l.store.settings.Under) {
			o.dropLocal(ctx, d)
		}
	}
}

// drop drops the copies d names from every open layer over the instance d names, ignoring case, or from every open
// layer when d names none.
func (r *relay) drop(ctx context.Context, d drop) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, l := range r.layers {
		if d.Under == "" || strings.EqualFold(l.store.settings.Under, d.Under) {
			l.dropLocal(ctx, d)
		}
	}
}

// broadcast sends d to the other replicas, on a context detached from ctx and bounded by [broadcastTimeout]. A failure
// is counted and logged, once per run of failures, and never fails the change: L2 has it, and the other replicas'
// copies lapse within their cap.
func (s *Store) broadcast(ctx context.Context, d drop) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), broadcastTimeout)
	defer cancel()

	err := s.sender.Broadcast(ctx, Topic, d)
	if err == nil {
		s.failing.Store(false)

		return
	}

	s.dropFailures.Add(ctx, 1, metric.WithAttributes(attribute.String("cache.instance", s.name)))

	if !s.failing.Swap(true) {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "broadcasting cache drop",
			slog.String("cache.instance", s.name), slog.String("error", err.Error()))
	}
}

// Get is [Store.Get] on this opening.
func (l *layer) Get(ctx context.Context, key string) ([]byte, time.Duration, error) {
	value, ttl, err := l.local(ctx, key)

	if err != nil || value != nil {
		return value, ttl, err
	}

	generation := l.generation(key).Load()

	value, ttl, err = l.l2.Get(ctx, key)

	if err != nil || value == nil {
		return value, ttl, err
	}

	l.copy(ctx, generation, key, value, ttl)

	return value, ttl, nil
}

// GetMany is [Store.GetMany] on this opening.
func (l *layer) GetMany(ctx context.Context, keys []string) ([]cache.Entry, error) {
	entries := make([]cache.Entry, len(keys))

	var missing []int

	for i, key := range keys {
		value, ttl, err := l.local(ctx, key)
		if err != nil {
			return nil, err
		}

		if value == nil {
			missing = append(missing, i)

			continue
		}

		entries[i] = cache.Entry{Value: value, TTL: ttl}
	}

	if len(missing) == 0 {
		return entries, nil
	}

	generations := make([]uint64, len(missing))

	for j, i := range missing {
		generations[j] = l.generation(keys[i]).Load()
	}

	fetched, err := l.getUnder(ctx, keys, missing)
	if err != nil {
		return nil, err
	}

	for j, i := range missing {
		entries[i] = fetched[j]

		if fetched[j].Value != nil {
			l.copy(ctx, generations[j], keys[i], fetched[j].Value, fetched[j].TTL)
		}
	}

	return entries, nil
}

// Put is [Store.Put] on this opening.
func (l *layer) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	err := l.l2.Put(ctx, key, value, ttl)

	l.changed(ctx, drop{Keys: []string{key}})

	return err
}

// PutMany is [Store.PutMany] on this opening.
func (l *layer) PutMany(ctx context.Context, values map[string][]byte, ttl time.Duration) error {
	err := l.putUnder(ctx, values, ttl)

	if len(values) == 0 {
		return err
	}

	keys := make([]string, 0, len(values))

	for key := range values {
		keys = append(keys, key)
	}

	l.changed(ctx, drop{Keys: keys})

	return err
}

// CompareAndSwap is [Store.CompareAndSwap] on this opening.
func (l *layer) CompareAndSwap(ctx context.Context, key string, old, value []byte, ttl time.Duration) (bool, error) {
	swapped, err := l.l2.CompareAndSwap(ctx, key, old, value, ttl)

	l.dropped(ctx, swapped || err != nil, key)

	return swapped, err
}

// Increment is [Store.Increment] on this opening.
func (l *layer) Increment(ctx context.Context, key string, by int64) (int64, bool, error) {
	n, found, err := l.l2.Increment(ctx, key, by)

	unchanged := errors.Is(err, cache.ErrNotInteger) || errors.Is(err, cache.ErrOverflow)

	l.dropped(ctx, (found || err != nil) && !unchanged, key)

	return n, found, err
}

// Forget is [Store.Forget] on this opening.
func (l *layer) Forget(ctx context.Context, key string) error {
	err := l.l2.Forget(ctx, key)

	l.changed(ctx, drop{Keys: []string{key}})

	return err
}

// Flush is [Store.Flush] on this opening.
func (l *layer) Flush(ctx context.Context) error {
	err := l.l2.Flush(ctx)

	l.changed(ctx, drop{All: true})

	return err
}

// Close is [Store.Close] on this opening.
func (l *layer) Close(ctx context.Context) error {
	l.store.relay.remove(l)

	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()

	sent := make(chan struct{})

	go func() {
		l.drops.Wait()
		close(sent)
	}()

	select {
	case <-sent:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// local returns key's copy from L1 and the lifetime its value has left, or nil when L1 holds none.
func (l *layer) local(ctx context.Context, key string) ([]byte, time.Duration, error) {
	b, _, err := l.l1.Get(ctx, key)

	if err != nil || len(b) < deadlineSize {
		return nil, 0, err
	}

	deadline := int64(binary.BigEndian.Uint64(b)) //nolint:gosec // encode writes a non-negative int64.
	ttl := time.Duration(deadline - int64(time.Since(l.start)))

	if ttl <= 0 {
		return nil, 0, nil
	}

	return b[deadlineSize:], ttl, nil
}

// copy keeps value, read from L2 with ttl left, in L1 for the shorter of the cap and ttl. Its compare-and-swap from no
// value keeps whichever concurrent read copied the key first. When a change or a drop landed since generation, read
// before L2 was, it drops the copy again.
func (l *layer) copy(ctx context.Context, generation uint64, key string, value []byte, ttl time.Duration) {
	local := context.WithoutCancel(ctx)

	_, _ = l.l1.CompareAndSwap(local, key, nil, l.encode(value, ttl), min(l.maxTTL, ttl))

	if l.generation(key).Load() != generation {
		_ = l.l1.Forget(local, key)
	}
}

// generation returns the counter guarding key's stripe.
func (l *layer) generation(key string) *atomic.Uint64 {
	return &l.generations[l.stripe(key)]
}

// stripe returns the index of key's stripe.
func (l *layer) stripe(key string) int {
	return int(maphash.String(l.seed, key) % stripes)
}

// dropped drops key's copy from L1 and, when write is set, broadcasts a drop of it.
func (l *layer) dropped(ctx context.Context, write bool, key string) {
	if write {
		l.changed(ctx, drop{Keys: []string{key}})

		return
	}

	l.dropLocal(context.WithoutCancel(ctx), drop{Keys: []string{key}})
}

// changed drops d's copies from L1, and from the L1 of every sibling layer open over the same instance, after a change
// to L2, whether L2 accepted it or failed with the outcome unknown, and broadcasts d, naming that instance, on a
// goroutine of its own, so a broadcast that hangs never holds up the change; drops are idempotent, so their order
// doesn't matter. The siblings are dropped here since the broadcast skips this process. L1 is updated on a context that
// can't end, so a caller leaving after L2 accepted the change can't leave a stale copy. Once Close has begun, the drop
// is sent before changed returns.
func (l *layer) changed(ctx context.Context, d drop) {
	d.Under = l.store.settings.Under

	l.dropLocal(context.WithoutCancel(ctx), d)
	l.store.relay.siblings(context.WithoutCancel(ctx), l, d)

	l.mu.RLock()
	defer l.mu.RUnlock()

	if l.closed {
		l.store.broadcast(ctx, d)

		return
	}

	l.drops.Go(func() { l.store.broadcast(ctx, d) })
}

// dropLocal drops the copies d names from L1, bumping the generation of each key's stripe, or of every stripe for all.
func (l *layer) dropLocal(ctx context.Context, d drop) {
	if d.All {
		for i := range l.generations {
			l.generations[i].Add(1)
		}

		_ = l.l1.Flush(ctx)

		return
	}

	for _, key := range d.Keys {
		l.generation(key).Add(1)

		_ = l.l1.Forget(ctx, key)
	}
}

// encode returns value prefixed with its deadline, ttl from now on the store's monotonic clock, saturating at the
// clock's end.
func (l *layer) encode(value []byte, ttl time.Duration) []byte {
	now := int64(time.Since(l.start))
	deadline := int64(math.MaxInt64)

	if int64(ttl) < math.MaxInt64-now {
		deadline = now + int64(ttl)
	}

	b := make([]byte, deadlineSize, deadlineSize+len(value))

	binary.BigEndian.PutUint64(b, uint64(deadline))

	return append(b, value...)
}

// getUnder reads the keys at indexes from L2, in one call when L2 batches.
func (l *layer) getUnder(ctx context.Context, keys []string, indexes []int) ([]cache.Entry, error) {
	want := make([]string, len(indexes))

	for j, i := range indexes {
		want[j] = keys[i]
	}

	if many, ok := l.l2.(cache.ManyStore); ok {
		return many.GetMany(ctx, want)
	}

	entries := make([]cache.Entry, len(want))

	for j, key := range want {
		value, ttl, err := l.l2.Get(ctx, key)
		if err != nil {
			return nil, err
		}

		entries[j] = cache.Entry{Value: value, TTL: ttl}
	}

	return entries, nil
}

// putUnder stores values in L2, in one call when L2 batches.
func (l *layer) putUnder(ctx context.Context, values map[string][]byte, ttl time.Duration) error {
	if many, ok := l.l2.(cache.ManyStore); ok {
		return many.PutMany(ctx, values, ttl)
	}

	for key, value := range values {
		if err := l.l2.Put(ctx, key, value, ttl); err != nil {
			return err
		}
	}

	return nil
}
