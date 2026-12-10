package cachetiered

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/maphash"
	"log/slog"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/cache"
)

// mode is the name Module registers the connector under.
const mode = "tiered"

// Topic is the broadcast topic drops travel on. broadcast's connectors already keep one service's topics apart from
// another's, so it's a constant.
const Topic = "cachetiered"

// instrumentationName names the meter the connector counts failed drops through.
const instrumentationName = "go.saifmahmud.name/pkg/cache/cachetiered"

// broadcastTimeout bounds a drop's broadcast, which runs on a context detached from the caller's, so a caller leaving
// once L2 accepted a change still tells the other replicas.
const broadcastTimeout = 5 * time.Second

// stripes is how many generation counters guard L1's copies, each a stripe of keys chosen by hash, so a change to one
// key only discards the copies concurrent reads make of keys in its stripe.
const stripes = 256

// deadlineSize is how many bytes each L1 copy's deadline takes, ahead of the value.
const deadlineSize = 8

// Params is [New]'s input.
type Params struct {
	fx.In

	// Config is the connector's section.
	Config Config

	// Sender broadcasts drops to the service's other replicas. broadcast's Module provides it.
	Sender broadcast.Sender

	// MeterProvider counts drops that failed to broadcast on cache.tiered.drop_failures when it's set. Absent, a
	// no-op, never OpenTelemetry's global.
	MeterProvider metric.MeterProvider `optional:"true"`

	// Logger logs, at warn, a drop that failed to broadcast, once per run of such failures. Absent, nothing is logged.
	Logger *slog.Logger `optional:"true"`
}

// Connector is the tiered cache connector, a [cache.Layered] one. Building it opens nothing; [Connector.OpenOver]
// opens its store over the store beneath. It's safe for concurrent use.
type Connector struct {
	cfg          Config
	sender       broadcast.Sender
	logger       *slog.Logger
	dropFailures metric.Int64Counter

	// relay hands drops from other replicas to the open store.
	relay *relay

	// failing is set while drops keep failing to broadcast, so the failure is logged once per run.
	failing atomic.Bool
}

// relay hands the drops [Topic] carries to the store open at the time, if any. It's apart from the [Connector], so the
// subscriber [Module] registers needs nothing from broadcast's graph: the [Connector] takes broadcast's Sender, which
// itself takes the subscribers.
type relay struct {
	// active is the store the latest OpenOver opened, until it closes.
	active atomic.Pointer[store]
}

// drop is the message a change broadcasts: the keys whose copies are stale, or every key.
type drop struct {
	Keys []string `json:"keys,omitempty"`
	All  bool     `json:"all,omitempty"`
}

// store is the tiered connector's [cache.ManyStore]: L1, a [cache.Memory] of copies, over L2, the store beneath.
type store struct {
	conn   *Connector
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

// New returns a [Connector] over p. It fails when the failed-drop counter can't be created.
func New(p Params) (*Connector, error) {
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

	return &Connector{cfg: p.Config, sender: p.Sender, logger: logger, dropFailures: dropFailures, relay: &relay{}}, nil
}

// Under returns [Config].Under, the mode of the store beneath.
func (c *Connector) Under() string {
	return c.cfg.Under
}

// Open fails with [ErrOpenedAlone]: cache opens a [cache.Layered] connector with [Connector.OpenOver].
func (c *Connector) Open(context.Context) (cache.Store, error) {
	return nil, ErrOpenedAlone
}

// OpenOver returns a store with an empty L1, bounded by [Config].MaxBytes, over under, its L2, and makes it the store
// drops from other replicas reach. The store is a [cache.ManyStore], batching on L2 when L2 does. Closing it never
// closes under.
func (c *Connector) OpenOver(_ context.Context, under cache.Store) (cache.Store, error) {
	s := &store{
		conn:   c,
		l1:     cache.NewMemory(cache.MemoryConfig{MaxBytes: c.cfg.MaxBytes}),
		l2:     under,
		maxTTL: c.cfg.maxTTL(),
		start:  time.Now(),
		seed:   maphash.MakeSeed(),
	}

	c.relay.active.Store(s)

	return s, nil
}

// Subscriber returns the subscriber of [Topic] that drops the open store's copies of the keys other replicas changed,
// skipping the process's own broadcasts. Before a store opens, and once it closes, it drops nothing. [Module]
// registers it; an app building the connector by hand registers it with broadcast itself.
func (c *Connector) Subscriber() broadcast.Subscriber {
	return c.relay.subscriber()
}

// subscriber returns the subscriber of [Topic] that hands drops to the open store, skipping the process's own.
func (r *relay) subscriber() broadcast.Subscriber {
	return broadcast.NewSubscriber(Topic, r.receive, broadcast.SkipSelf())
}

// receive drops the copies d names from the open store's L1.
func (r *relay) receive(ctx context.Context, d drop) error {
	if s := r.active.Load(); s != nil {
		s.dropLocal(context.WithoutCancel(ctx), d)
	}

	return nil
}

// broadcast sends d to the other replicas, on a context detached from ctx and bounded by [broadcastTimeout]. A failure
// is counted and logged, once per run of failures, and never fails the change: L2 has it, and the other replicas'
// copies lapse within their cap.
func (c *Connector) broadcast(ctx context.Context, d drop) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), broadcastTimeout)
	defer cancel()

	err := c.sender.Broadcast(ctx, Topic, d)
	if err == nil {
		c.failing.Store(false)

		return
	}

	c.dropFailures.Add(ctx, 1)

	if !c.failing.Swap(true) {
		c.logger.LogAttrs(ctx, slog.LevelWarn, "broadcasting cache drop",
			slog.String("error", err.Error()))
	}
}

// Get returns key's copy from L1, or reads it from L2 and copies a value it finds into L1, for the shorter of the cap
// and the lifetime L2 reports it has left. Either way the lifetime is what the value has left in L2.
func (s *store) Get(ctx context.Context, key string) ([]byte, time.Duration, error) {
	value, ttl, err := s.local(ctx, key)

	if err != nil || value != nil {
		return value, ttl, err
	}

	generation := s.generation(key).Load()

	value, ttl, err = s.l2.Get(ctx, key)

	if err != nil || value == nil {
		return value, ttl, err
	}

	s.copy(ctx, generation, key, value, ttl)

	return value, ttl, nil
}

// GetMany returns each key's copy from L1, reading the rest from L2, in one call when L2 batches, and copying what it
// finds into L1.
func (s *store) GetMany(ctx context.Context, keys []string) ([]cache.Entry, error) {
	entries := make([]cache.Entry, len(keys))

	var missing []int

	for i, key := range keys {
		value, ttl, err := s.local(ctx, key)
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
		generations[j] = s.generation(keys[i]).Load()
	}

	fetched, err := s.getUnder(ctx, keys, missing)
	if err != nil {
		return nil, err
	}

	for j, i := range missing {
		entries[i] = fetched[j]

		if fetched[j].Value != nil {
			s.copy(ctx, generations[j], keys[i], fetched[j].Value, fetched[j].TTL)
		}
	}

	return entries, nil
}

// Put stores value in L2, then drops key's copy from L1, and broadcasts a drop of key. The next read copies the value
// from L2: copying it into L1 here would let two writers in this process interleave, leaving L1 with the value whose L2
// write came first.
func (s *store) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	err := s.l2.Put(ctx, key, value, ttl)

	s.changed(ctx, drop{Keys: []string{key}})

	return err
}

// PutMany stores values in L2, in one call when L2 batches, then drops their copies from L1, and broadcasts one drop
// of their keys. Given no values, it changes nothing and broadcasts nothing.
func (s *store) PutMany(ctx context.Context, values map[string][]byte, ttl time.Duration) error {
	err := s.putUnder(ctx, values, ttl)

	if len(values) == 0 {
		return err
	}

	keys := make([]string, 0, len(values))

	for key := range values {
		keys = append(keys, key)
	}

	s.changed(ctx, drop{Keys: keys})

	return err
}

// CompareAndSwap swaps on L2 alone, so it stays atomic across replicas, and drops key's copy. It broadcasts a drop of
// key when the swap may have written: when it swapped, or failed with an error that leaves the outcome unknown.
func (s *store) CompareAndSwap(ctx context.Context, key string, old, value []byte, ttl time.Duration) (bool, error) {
	swapped, err := s.l2.CompareAndSwap(ctx, key, old, value, ttl)

	s.dropped(ctx, swapped || err != nil, key)

	return swapped, err
}

// Increment increments on L2 alone, so it stays atomic across replicas, and drops key's copy. It broadcasts a drop of
// key when the increment may have written: when it found the counter, or failed with an error that leaves the outcome
// unknown, but not with [cache.ErrNotInteger] or [cache.ErrOverflow], which change nothing.
func (s *store) Increment(ctx context.Context, key string, by int64) (int64, bool, error) {
	n, found, err := s.l2.Increment(ctx, key, by)

	unchanged := errors.Is(err, cache.ErrNotInteger) || errors.Is(err, cache.ErrOverflow)

	s.dropped(ctx, (found || err != nil) && !unchanged, key)

	return n, found, err
}

// Forget removes key from L2, then drops its copy from L1, and broadcasts a drop of key.
func (s *store) Forget(ctx context.Context, key string) error {
	err := s.l2.Forget(ctx, key)

	s.changed(ctx, drop{Keys: []string{key}})

	return err
}

// Flush flushes L2, then clears L1, and broadcasts a drop of every key.
func (s *store) Flush(ctx context.Context) error {
	err := s.l2.Flush(ctx)

	s.changed(ctx, drop{All: true})

	return err
}

// Close stops drops from other replicas reaching the store and waits for its own drops in flight, each bounded by
// [broadcastTimeout], until ctx ends, returning ctx's error then. It never closes L2, which cache owns.
func (s *store) Close(ctx context.Context) error {
	s.conn.relay.active.CompareAndSwap(s, nil)

	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()

	sent := make(chan struct{})

	go func() {
		s.drops.Wait()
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
func (s *store) local(ctx context.Context, key string) ([]byte, time.Duration, error) {
	b, _, err := s.l1.Get(ctx, key)

	if err != nil || len(b) < deadlineSize {
		return nil, 0, err
	}

	deadline := int64(binary.BigEndian.Uint64(b)) //nolint:gosec // encode writes a non-negative int64.
	ttl := time.Duration(deadline - int64(time.Since(s.start)))

	if ttl <= 0 {
		return nil, 0, nil
	}

	return b[deadlineSize:], ttl, nil
}

// copy keeps value, read from L2 with ttl left, in L1 for the shorter of the cap and ttl. Its compare-and-swap from no
// value keeps whichever concurrent read copied the key first. When a change or a drop landed since generation, read
// before L2 was, it drops the copy again.
func (s *store) copy(ctx context.Context, generation uint64, key string, value []byte, ttl time.Duration) {
	local := context.WithoutCancel(ctx)

	_, _ = s.l1.CompareAndSwap(local, key, nil, s.encode(value, ttl), min(s.maxTTL, ttl))

	if s.generation(key).Load() != generation {
		_ = s.l1.Forget(local, key)
	}
}

// generation returns the counter guarding key's stripe.
func (s *store) generation(key string) *atomic.Uint64 {
	return &s.generations[s.stripe(key)]
}

// stripe returns the index of key's stripe.
func (s *store) stripe(key string) int {
	return int(maphash.String(s.seed, key) % stripes)
}

// dropped drops key's copy from L1 and, when write is set, broadcasts a drop of it.
func (s *store) dropped(ctx context.Context, write bool, key string) {
	if write {
		s.changed(ctx, drop{Keys: []string{key}})

		return
	}

	s.dropLocal(context.WithoutCancel(ctx), drop{Keys: []string{key}})
}

// changed drops d's copies from L1 after a change to L2, whether L2 accepted it or failed with the outcome unknown, and
// broadcasts d on a goroutine of its own, so a broadcast that hangs never holds up the change; drops are idempotent, so
// their order doesn't matter. L1 is updated on a context that can't end, so a caller leaving after L2 accepted the
// change can't leave a stale copy. Once Close has begun, the drop is sent before changed returns.
func (s *store) changed(ctx context.Context, d drop) {
	s.dropLocal(context.WithoutCancel(ctx), d)

	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.closed {
		s.conn.broadcast(ctx, d)

		return
	}

	s.drops.Go(func() { s.conn.broadcast(ctx, d) })
}

// dropLocal drops the copies d names from L1, bumping the generation of each key's stripe, or of every stripe for all.
func (s *store) dropLocal(ctx context.Context, d drop) {
	if d.All {
		for i := range s.generations {
			s.generations[i].Add(1)
		}

		_ = s.l1.Flush(ctx)

		return
	}

	for _, key := range d.Keys {
		s.generation(key).Add(1)

		_ = s.l1.Forget(ctx, key)
	}
}

// encode returns value prefixed with its deadline, ttl from now on the store's monotonic clock, saturating at the
// clock's end.
func (s *store) encode(value []byte, ttl time.Duration) []byte {
	now := int64(time.Since(s.start))
	deadline := int64(math.MaxInt64)

	if int64(ttl) < math.MaxInt64-now {
		deadline = now + int64(ttl)
	}

	b := make([]byte, deadlineSize, deadlineSize+len(value))

	binary.BigEndian.PutUint64(b, uint64(deadline))

	return append(b, value...)
}

// getUnder reads the keys at indexes from L2, in one call when L2 batches.
func (s *store) getUnder(ctx context.Context, keys []string, indexes []int) ([]cache.Entry, error) {
	want := make([]string, len(indexes))

	for j, i := range indexes {
		want[j] = keys[i]
	}

	if many, ok := s.l2.(cache.ManyStore); ok {
		return many.GetMany(ctx, want)
	}

	entries := make([]cache.Entry, len(want))

	for j, key := range want {
		value, ttl, err := s.l2.Get(ctx, key)
		if err != nil {
			return nil, err
		}

		entries[j] = cache.Entry{Value: value, TTL: ttl}
	}

	return entries, nil
}

// putUnder stores values in L2, in one call when L2 batches.
func (s *store) putUnder(ctx context.Context, values map[string][]byte, ttl time.Duration) error {
	if many, ok := s.l2.(cache.ManyStore); ok {
		return many.PutMany(ctx, values, ttl)
	}

	for key, value := range values {
		if err := s.l2.Put(ctx, key, value, ttl); err != nil {
			return err
		}
	}

	return nil
}
