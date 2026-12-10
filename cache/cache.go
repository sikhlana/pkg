// Package cache keeps values by key for a lifetime, encoded as JSON, in the store of a connector the operator selects
// by name from those the app registers with [ProvideConnector]. Typed reads and read-through are package functions
// over an injected [*Cache] ([Get], [Many], [Pull], [Remember], [Flexible]); untyped calls are its methods.
package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
	"golang.org/x/sync/singleflight"
)

// maxKeyLength bounds a key in bytes.
const maxKeyLength = 1024

// detachedTimeout bounds a store call the cache makes on a context detached from the one that led to it, which may have
// ended: storing a loaded value, and giving up a refresh claim.
const detachedTimeout = 5 * time.Second

// swapRetries bounds how many times [Cache.Touch], [Pull] and [Cache.IncrementOrAdd] retry after losing a race to a
// concurrent write, before failing with [ErrContended].
const swapRetries = 3

// Params is [New]'s input.
type Params struct {
	fx.In

	// Lifecycle opens the connector's store when the app starts and closes it when the app stops.
	Lifecycle fx.Lifecycle

	// Connector is the connector [Config.Mode] selects. [Module] selects it from the registered connectors.
	Connector Connector `name:"cache:connector::selected"`

	// Under is the connector beneath Connector when Connector is [Layered], and nil otherwise. [Module] selects it from
	// the registered connectors by [Layered.Under].
	Under Connector `name:"cache:connector::under"`

	// Logger logs, at warn, a loaded value the store failed to keep, once per run of such failures, and a failed
	// background refresh, once per run of refresh failures and not when the refresh's own window ended it. Absent,
	// nothing is logged.
	Logger *slog.Logger `optional:"true"`

	// TracerProvider and MeterProvider record a span per loader call and count operations by outcome, when either is
	// set. Each one absent is a no-op, never OpenTelemetry's global.
	TracerProvider trace.TracerProvider `optional:"true"`
	MeterProvider  metric.MeterProvider `optional:"true"`
}

// Cache keeps values by key on the selected connector's store. Values are encoded with encoding/json; counters are
// kept as decimal integers, so they read back as integers. Every value has a lifetime: a write with a lifetime of zero
// or less stores nothing and removes the key. It's safe for concurrent use.
type Cache struct {
	connector Connector
	under     Connector
	logger    *slog.Logger
	instr     *instruments

	group singleflight.Group

	// mu guards the open stores and the stop context, and orders tracked work against the stop that waits for it.
	mu         sync.RWMutex
	store      Store
	underStore Store
	stop       context.Context //nolint:containedctx // Cancels loads and refreshes when the app stops.
	cancelStop context.CancelFunc
	work       sync.WaitGroup

	flightsMu sync.Mutex
	flights   map[string]*flight
	flightSeq uint64

	// writeFailing is set while loaded values keep failing to be stored, so the failure is logged once per run.
	writeFailing atomic.Bool

	// refreshFailing is set while background refreshes keep failing, so the failure is logged once per run.
	refreshFailing atomic.Bool
}

// New returns a [Cache] that opens p.Connector's store, over p.Under's when p.Connector is [Layered], when the app
// starts, and closes them when the app stops.
func New(p Params) (*Cache, error) {
	instr, err := newInstruments(p.TracerProvider, p.MeterProvider)
	if err != nil {
		return nil, err
	}

	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	c := &Cache{
		connector: p.Connector,
		under:     p.Under,
		logger:    logger,
		instr:     instr,
		flights:   map[string]*flight{},
	}

	p.Lifecycle.Append(fx.Hook{OnStart: c.open, OnStop: c.close})

	return c, nil
}

// open opens the connector's store, and the one beneath it first when the connector is [Layered].
func (c *Cache) open(ctx context.Context) error {
	s, under, err := c.openStores(ctx)
	if err != nil {
		return err
	}

	stop, cancel := context.WithCancel(context.Background())

	c.mu.Lock()
	c.store, c.underStore, c.stop, c.cancelStop = s, under, stop, cancel
	c.mu.Unlock()

	return nil
}

// openStores opens the connector's store and, when the connector is [Layered], the store beneath it, which it opens
// first and closes again when the layer fails to open.
func (c *Cache) openStores(ctx context.Context) (Store, Store, error) {
	layered, ok := c.connector.(Layered)

	if !ok {
		s, err := c.connector.Open(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("opening cache store: %w", err)
		}

		return s, nil, nil
	}

	if c.under == nil {
		return nil, nil, fmt.Errorf("%w: %q beneath the selected connector", ErrUnknownMode, layered.Under())
	}

	if _, nested := c.under.(Layered); nested {
		return nil, nil, fmt.Errorf("%w: %q beneath the selected connector", ErrLayeredUnder, layered.Under())
	}

	under, err := c.under.Open(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("opening cache store %s: %w", layered.Under(), err)
	}

	s, err := layered.OpenOver(ctx, under)
	if err != nil {
		return nil, nil, errors.Join(fmt.Errorf("opening cache store: %w", err), closeStore(ctx, under))
	}

	return s, under, nil
}

// close cancels loads and refreshes and waits for them, then closes the store, and the store beneath it after it.
// Operations after it begins fail with [ErrNotStarted].
func (c *Cache) close(ctx context.Context) error {
	c.mu.Lock()
	s, under, cancel := c.store, c.underStore, c.cancelStop

	// Cancelled before it's cleared, so work that finds the cache stopped sees its stop context ended too.
	if cancel != nil {
		cancel()
	}

	c.store, c.underStore, c.stop, c.cancelStop = nil, nil, nil, nil
	c.mu.Unlock()

	if s == nil {
		return nil
	}

	errs := []error{c.drain(ctx), closeStore(ctx, s)}

	if under != nil {
		errs = append(errs, closeStore(ctx, under))
	}

	return errors.Join(errs...)
}

// drain waits for tracked loads and refreshes to end, or until ctx ends.
func (c *Cache) drain(ctx context.Context) error {
	done := make(chan struct{})

	go func() {
		c.work.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("waiting for cache loads: %w", ctx.Err())
	}
}

// track counts one load or refresh as running, so stopping waits for it, and returns the context the stop cancels,
// reporting false once the cache has begun to stop. A caller given true calls c.work.Done when it ends.
func (c *Cache) track() (context.Context, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.store == nil {
		return nil, false
	}

	c.work.Add(1)

	return c.stop, true
}

// closeStore closes s.
func closeStore(ctx context.Context, s Store) error {
	if err := s.Close(ctx); err != nil {
		return fmt.Errorf("closing cache store: %w", err)
	}

	return nil
}

// begin returns the open store once key is valid and the cache has started.
func (c *Cache) begin(key string) (Store, error) {
	if err := checkKey(key); err != nil {
		return nil, err
	}

	return c.current()
}

// current returns the open store, or [ErrNotStarted].
func (c *Cache) current() (Store, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.store == nil {
		return nil, ErrNotStarted
	}

	return c.store, nil
}

// checkKey returns [ErrInvalidKey] for a key that is empty, longer than maxKeyLength bytes, or holds "#".
func checkKey(key string) error {
	if key == "" || len(key) > maxKeyLength || strings.Contains(key, "#") {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}

	return nil
}

// Get returns key's value decoded as T, reporting false with a nil error when key holds none. A value that doesn't
// decode as T is an error, not a miss, as is a store failure. It fails with [ErrInvalidKey] or [ErrNotStarted] without
// calling the store.
func Get[T any](ctx context.Context, c *Cache, key string) (T, bool, error) {
	var zero T

	s, err := c.begin(key)
	if err != nil {
		return zero, false, err
	}

	b, _, err := s.Get(ctx, key)
	if err != nil {
		c.instr.count(ctx, opGet, outcomeError)

		return zero, false, fmt.Errorf("getting cache key %s: %w", key, err)
	}

	if b == nil {
		c.instr.count(ctx, opGet, outcomeMiss)

		return zero, false, nil
	}

	v, err := decode[T](key, b)
	if err != nil {
		c.instr.count(ctx, opGet, outcomeError)

		return zero, false, err
	}

	c.instr.count(ctx, opGet, outcomeHit)

	return v, true, nil
}

// Many returns the values of keys that hold one, decoded as T, by key; a missing key is absent from the map. It reads
// them in one call when the store is a [ManyStore], and counts one outcome for the call: hit when any key held a
// value. A value that doesn't decode as T fails the call. It fails with
// [ErrInvalidKey] or [ErrNotStarted] without calling the store.
func Many[T any](ctx context.Context, c *Cache, keys []string) (map[string]T, error) {
	for _, key := range keys {
		if err := checkKey(key); err != nil {
			return nil, err
		}
	}

	s, err := c.current()
	if err != nil {
		return nil, err
	}

	entries, err := getMany(ctx, s, keys)
	if err != nil {
		c.instr.count(ctx, opMany, outcomeError)

		return nil, fmt.Errorf("getting cache keys: %w", err)
	}

	values := make(map[string]T, len(keys))

	for i, e := range entries {
		if e.Value == nil {
			continue
		}

		v, decodeErr := decode[T](keys[i], e.Value)
		if decodeErr != nil {
			c.instr.count(ctx, opMany, outcomeError)

			return nil, decodeErr
		}

		values[keys[i]] = v
	}

	if len(values) == 0 {
		c.instr.count(ctx, opMany, outcomeMiss)
	} else {
		c.instr.count(ctx, opMany, outcomeHit)
	}

	return values, nil
}

// Pull returns key's value decoded as T and removes it, in one compare-and-swap, so of concurrent pulls only one gets
// the value. It reports false with a nil error when key holds none, and leaves a value that doesn't decode as T in
// place, returning an error. It fails with [ErrContended] when concurrent writes keep changing the value between its
// read and its removal, and with [ErrInvalidKey] or [ErrNotStarted] without calling the store.
func Pull[T any](ctx context.Context, c *Cache, key string) (T, bool, error) {
	var (
		zero T
		v    T
	)

	s, err := c.begin(key)
	if err != nil {
		return zero, false, err
	}

	found, err := c.swap(ctx, s, key, 0, func(b []byte) ([]byte, error) {
		var decodeErr error

		v, decodeErr = decode[T](key, b)

		return nil, decodeErr
	})

	switch {
	case err != nil:
		c.instr.count(ctx, opPull, outcomeError)

		return zero, false, err
	case !found:
		c.instr.count(ctx, opPull, outcomeMiss)

		return zero, false, nil
	default:
		c.instr.count(ctx, opPull, outcomeHit)

		return v, true, nil
	}
}

// Has reports whether key holds a value. It fails with [ErrInvalidKey] or [ErrNotStarted] without calling the store.
func (c *Cache) Has(ctx context.Context, key string) (bool, error) {
	s, err := c.begin(key)
	if err != nil {
		return false, err
	}

	b, _, err := s.Get(ctx, key)
	if err != nil {
		c.instr.count(ctx, opHas, outcomeError)

		return false, fmt.Errorf("getting cache key %s: %w", key, err)
	}

	if b == nil {
		c.instr.count(ctx, opHas, outcomeMiss)

		return false, nil
	}

	c.instr.count(ctx, opHas, outcomeHit)

	return true, nil
}

// Put stores value under key for ttl, replacing what it held; a ttl of zero or less removes key instead. It fails
// with an error for a value encoding/json can't encode, and with [ErrInvalidKey] or [ErrNotStarted], without calling
// the store.
func (c *Cache) Put(ctx context.Context, key string, value any, ttl time.Duration) error {
	s, err := c.begin(key)
	if err != nil {
		return err
	}

	b, err := encode(key, value)
	if err != nil {
		return err
	}

	if err = put(ctx, s, key, b, ttl); err != nil {
		c.instr.count(ctx, opPut, outcomeError)

		return err
	}

	c.instr.count(ctx, opPut, outcomeStored)

	return nil
}

// PutMany stores each of values under its key for ttl, as [Cache.Put] does, in one call when the store is a
// [ManyStore]. Every key is checked and every value encoded before the store is called.
func (c *Cache) PutMany(ctx context.Context, values map[string]any, ttl time.Duration) error {
	encoded := make(map[string][]byte, len(values))

	for key, value := range values {
		if err := checkKey(key); err != nil {
			return err
		}

		b, err := encode(key, value)
		if err != nil {
			return err
		}

		encoded[key] = b
	}

	s, err := c.current()
	if err != nil {
		return err
	}

	if err = putMany(ctx, s, encoded, ttl); err != nil {
		c.instr.count(ctx, opPutMany, outcomeError)

		return err
	}

	c.instr.count(ctx, opPutMany, outcomeStored)

	return nil
}

// Add stores value under key for ttl only when key holds no value, deciding and writing in one atomic step, and
// reports whether it stored it. A ttl of zero or less stores nothing and reports false. It fails with an error for a
// value encoding/json can't encode, and with [ErrInvalidKey] or [ErrNotStarted], without calling the store.
func (c *Cache) Add(ctx context.Context, key string, value any, ttl time.Duration) (bool, error) {
	s, err := c.begin(key)
	if err != nil {
		return false, err
	}

	b, err := encode(key, value)
	if err != nil {
		return false, err
	}

	if ttl <= 0 {
		c.instr.count(ctx, opAdd, outcomeNotStored)

		return false, nil
	}

	added, err := s.CompareAndSwap(ctx, key, nil, b, ttl)
	if err != nil {
		c.instr.count(ctx, opAdd, outcomeError)

		return false, fmt.Errorf("adding cache key %s: %w", key, err)
	}

	if !added {
		c.instr.count(ctx, opAdd, outcomeNotStored)

		return false, nil
	}

	c.instr.count(ctx, opAdd, outcomeStored)

	return true, nil
}

// Touch gives key a new lifetime of ttl, keeping its value, and reports whether it held one; a ttl of zero or less
// removes it. It reads the value and swaps it for itself, retrying when a concurrent write changes it in between, and
// fails with [ErrContended] when such writes keep winning. It fails with [ErrInvalidKey] or [ErrNotStarted] without
// calling the store.
func (c *Cache) Touch(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	s, err := c.begin(key)
	if err != nil {
		return false, err
	}

	found, err := c.swap(ctx, s, key, ttl, func(b []byte) ([]byte, error) {
		if ttl <= 0 {
			return nil, nil
		}

		return b, nil
	})

	switch {
	case err != nil:
		c.instr.count(ctx, opTouch, outcomeError)

		return false, err
	case !found:
		c.instr.count(ctx, opTouch, outcomeMiss)

		return false, nil
	default:
		c.instr.count(ctx, opTouch, outcomeHit)

		return true, nil
	}
}

// Increment adds by, which may be negative, to the counter under key in one atomic step, keeping its lifetime, and
// returns the new value. It reports false, creating nothing, when key holds no value. It fails with [ErrNotInteger]
// when key holds a value that isn't an integer, a decimal in canonical form (an optional "-", then "0" alone or digits
// not starting with "0", with no "+" and no spaces), and with [ErrOverflow] when the result wouldn't fit an int64,
// changing nothing, and with [ErrInvalidKey] or [ErrNotStarted] without calling the store.
func (c *Cache) Increment(ctx context.Context, key string, by int64) (int64, bool, error) {
	s, err := c.begin(key)
	if err != nil {
		return 0, false, err
	}

	n, found, err := s.Increment(ctx, key, by)

	switch {
	case err != nil:
		c.instr.count(ctx, opIncrement, outcomeError)

		return 0, false, fmt.Errorf("incrementing cache key %s: %w", key, err)
	case !found:
		c.instr.count(ctx, opIncrement, outcomeMiss)

		return 0, false, nil
	default:
		c.instr.count(ctx, opIncrement, outcomeHit)

		return n, true, nil
	}
}

// IncrementOrAdd adds by to the counter under key as [Cache.Increment] does, or creates it at by for ttl when key holds
// no value, and returns the new value. A ttl of zero or less creates nothing, and returns by. It fails with
// [ErrContended] when the key keeps vanishing between its create and its increment, with [ErrNotInteger] for a value
// that isn't an integer in canonical form and [ErrOverflow], as [Cache.Increment] does, and with [ErrInvalidKey] or
// [ErrNotStarted] without calling the store.
func (c *Cache) IncrementOrAdd(ctx context.Context, key string, by int64, ttl time.Duration) (int64, error) {
	s, err := c.begin(key)
	if err != nil {
		return 0, err
	}

	n, err := incrementOrAdd(ctx, s, key, by, ttl)
	if err != nil {
		c.instr.count(ctx, opIncrementOrAdd, outcomeError)

		return 0, err
	}

	c.instr.count(ctx, opIncrementOrAdd, outcomeStored)

	return n, nil
}

// incrementOrAdd increments key on s, adds by when it's missing, and increments again when the add loses a race.
func incrementOrAdd(ctx context.Context, s Store, key string, by int64, ttl time.Duration) (int64, error) {
	for range swapRetries + 1 {
		n, found, err := s.Increment(ctx, key, by)
		if err != nil {
			return 0, fmt.Errorf("incrementing cache key %s: %w", key, err)
		}

		if found {
			return n, nil
		}

		if ttl <= 0 {
			return by, nil
		}

		added, err := s.CompareAndSwap(ctx, key, nil, strconv.AppendInt(nil, by, 10), ttl)
		if err != nil {
			return 0, fmt.Errorf("adding cache key %s: %w", key, err)
		}

		if added {
			return by, nil
		}
	}

	return 0, fmt.Errorf("%w: %q", ErrContended, key)
}

// Forget removes key. It fails with [ErrInvalidKey] or [ErrNotStarted] without calling the store.
func (c *Cache) Forget(ctx context.Context, key string) error {
	s, err := c.begin(key)
	if err != nil {
		return err
	}

	if err = s.Forget(ctx, key); err != nil {
		c.instr.count(ctx, opForget, outcomeError)

		return fmt.Errorf("forgetting cache key %s: %w", key, err)
	}

	c.instr.count(ctx, opForget, outcomeStored)

	return nil
}

// Flush removes every value the store keeps for this service, and no one else's. It fails with [ErrNotStarted]
// without calling the store.
func (c *Cache) Flush(ctx context.Context) error {
	s, err := c.current()
	if err != nil {
		return err
	}

	if err = s.Flush(ctx); err != nil {
		c.instr.count(ctx, opFlush, outcomeError)

		return fmt.Errorf("flushing cache: %w", err)
	}

	c.instr.count(ctx, opFlush, outcomeStored)

	return nil
}

// swap reads key on s and swaps its value for next's result, for ttl, retrying from the read when a concurrent write
// changes the value in between, up to swapRetries times, then failing with [ErrContended]. It reports false when key
// holds no value; an error from next ends it, changing nothing.
func (c *Cache) swap(ctx context.Context, s Store, key string, ttl time.Duration, next func([]byte) ([]byte, error),
) (bool, error) {
	for range swapRetries + 1 {
		b, _, err := s.Get(ctx, key)
		if err != nil {
			return false, fmt.Errorf("getting cache key %s: %w", key, err)
		}

		if b == nil {
			return false, nil
		}

		value, err := next(b)
		if err != nil {
			return false, err
		}

		swapped, err := s.CompareAndSwap(ctx, key, b, value, ttl)
		if err != nil {
			return false, fmt.Errorf("swapping cache key %s: %w", key, err)
		}

		if swapped {
			return true, nil
		}
	}

	return false, fmt.Errorf("%w: %q", ErrContended, key)
}

// forget removes key on s.
func forget(ctx context.Context, s Store, key string) error {
	if err := s.Forget(ctx, key); err != nil {
		return fmt.Errorf("forgetting cache key %s: %w", key, err)
	}

	return nil
}

// put stores b under key on s for ttl, or removes key for a ttl of zero or less.
func put(ctx context.Context, s Store, key string, b []byte, ttl time.Duration) error {
	if ttl <= 0 {
		return forget(ctx, s, key)
	}

	if err := s.Put(ctx, key, b, ttl); err != nil {
		return fmt.Errorf("putting cache key %s: %w", key, err)
	}

	return nil
}

// putMany stores values on s for ttl, in one call when s is a [ManyStore], or removes their keys for a ttl of zero or
// less.
func putMany(ctx context.Context, s Store, values map[string][]byte, ttl time.Duration) error {
	if ms, ok := s.(ManyStore); ok && ttl > 0 {
		if err := ms.PutMany(ctx, values, ttl); err != nil {
			return fmt.Errorf("putting cache keys: %w", err)
		}

		return nil
	}

	for key, b := range values {
		if err := put(ctx, s, key, b, ttl); err != nil {
			return err
		}
	}

	return nil
}

// getMany reads keys on s, in one call when s is a [ManyStore].
func getMany(ctx context.Context, s Store, keys []string) ([]Entry, error) {
	if ms, ok := s.(ManyStore); ok {
		return ms.GetMany(ctx, keys)
	}

	entries := make([]Entry, len(keys))

	for i, key := range keys {
		b, ttl, err := s.Get(ctx, key)
		if err != nil {
			return nil, err
		}

		entries[i] = Entry{Value: b, TTL: ttl}
	}

	return entries, nil
}

// encode returns value as JSON, with no trailing newline.
func encode(key string, value any) ([]byte, error) {
	b, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encoding cache key %s: %w", key, err)
	}

	return b, nil
}

// decode returns b decoded from JSON as T.
func decode[T any](key string, b []byte) (T, error) {
	var v T

	if err := json.Unmarshal(b, &v); err != nil {
		return v, fmt.Errorf("decoding cache key %s: %w", key, err)
	}

	return v, nil
}
