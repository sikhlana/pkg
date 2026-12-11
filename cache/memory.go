package cache

import (
	"bytes"
	"context"
	"maps"
	"math"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/maypok86/otter/v2"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
)

// Memory is a store in the process's memory, bounded by a byte budget, the one [Module] registers as memory, with the
// default budget, and as each memory instance declared in [Config.Memory]. Each entry
// weighs its key plus its value; the budget excludes otter's own overhead per entry, roughly 100 bytes, so many small
// entries use well over it. When the budget is full, otter's eviction policy decides what goes. It runs nothing in the
// background: expired entries are cleared by later writes and maintenance on the caller. It builds its entries on
// first use, so one built but never used costs nothing, and opening it does nothing; closing it empties it, though a
// write racing the close may survive into the next start. It's safe for concurrent use.
type Memory struct {
	config MemoryConfig

	once sync.Once

	// built is set once the entries exist, so closing a Memory never used doesn't build them.
	built   atomic.Bool
	clock   monotonicClock
	entries *otter.Cache[string, memoryEntry]
}

// memoryEntry is a value and its absolute deadline on the store's clock, in nanoseconds.
type memoryEntry struct {
	value    []byte
	deadline int64
}

// monotonicClock times entries on the monotonic clock, so a wall-clock step can't end or extend a lifetime. It gives
// no ticks, so the cache does no periodic clean-up of its own.
type monotonicClock struct {
	start time.Time
}

// NowNano returns the nanoseconds since the clock started.
func (c monotonicClock) NowNano() int64 {
	return int64(time.Since(c.start))
}

// Tick returns nil: the cache gets no ticks.
func (monotonicClock) Tick(time.Duration) <-chan time.Time {
	return nil
}

// deadlineExpiry expires each entry at its deadline, whatever wrote it, so an increment, which keeps the deadline,
// keeps the lifetime too. A deadline already passed gives a nanosecond: otter keeps an entry's current expiry for a
// duration of zero or less, which would leave a lapsed write live.
type deadlineExpiry struct {
	clock monotonicClock
}

func (e deadlineExpiry) remaining(entry otter.Entry[string, memoryEntry]) time.Duration {
	return max(time.Duration(entry.Value.deadline-e.clock.NowNano()), 1)
}

func (e deadlineExpiry) ExpireAfterCreate(entry otter.Entry[string, memoryEntry]) time.Duration {
	return e.remaining(entry)
}

func (e deadlineExpiry) ExpireAfterUpdate(entry otter.Entry[string, memoryEntry], _ memoryEntry) time.Duration {
	return e.remaining(entry)
}

func (deadlineExpiry) ExpireAfterRead(entry otter.Entry[string, memoryEntry]) time.Duration {
	return entry.ExpiresAfter()
}

// memoryParams is the input of the memory instances [Module] registers.
type memoryParams struct {
	fx.In

	Config Config
}

// newMemoryStores returns a memory instance per entry of p's memory section, in name order.
func newMemoryStores(p memoryParams) []NamedStore {
	stores := make([]NamedStore, 0, len(p.Config.Memory))

	for _, name := range slices.Sorted(maps.Keys(p.Config.Memory)) {
		c := p.Config.Memory[name]
		stores = append(
			stores,
			NamedStore{Name: name, Store: &memoryInstance{Memory: NewMemory(c), name: name, config: c}},
		)
	}

	return stores
}

// memoryInstance is a declared memory instance: a [Memory] that checks its section when it opens.
type memoryInstance struct {
	*Memory

	name   string
	config MemoryConfig
}

// memorySection holds one memory instance's section where an operator writes it, so its problems are keyed
// memory.<name>.<key>.
type memorySection struct {
	Memory map[string]MemoryConfig `mapstructure:"memory" validate:"dive"`
}

// Open checks the instance's section, then opens its [Memory].
func (m *memoryInstance) Open(ctx context.Context) error {
	if err := configvalidator.Validate(&memorySection{Memory: map[string]MemoryConfig{m.name: m.config}}); err != nil {
		return err //nolint:wrapcheck // Wrapped by the caller, which names the instance.
	}

	return m.Memory.Open(ctx)
}

// NewMemory returns an empty [Memory] bounded by c's byte budget, [DefaultMaxBytes] when it's zero or less. It builds
// nothing until first used.
func NewMemory(c MemoryConfig) *Memory {
	return &Memory{config: c}
}

// cache returns m's entries, building them on first use. m.clock is set once it has returned.
func (m *Memory) cache() *otter.Cache[string, memoryEntry] {
	m.once.Do(func() {
		m.clock = monotonicClock{start: time.Now()}
		m.entries = otter.Must(&otter.Options[string, memoryEntry]{
			MaximumWeight: uint64(m.config.maxBytes()), //nolint:gosec // maxBytes is always positive.
			Weigher: func(key string, e memoryEntry) uint32 {
				return uint32(min(uint64(len(key))+uint64(len(e.value)), math.MaxUint32))
			},
			ExpiryCalculator: deadlineExpiry{clock: m.clock},
			Clock:            m.clock,
			// Maintenance runs on the caller, so nothing runs in the background. Safe, since no Compute function
			// calls back into the cache and there's no OnDeletion.
			Executor: func(fn func()) { fn() },
		})
		m.built.Store(true)
	})

	return m.entries
}

// Open does nothing: m builds its entries on first use.
func (*Memory) Open(context.Context) error {
	return nil
}

// Get returns key's value and the lifetime it has left. It fails with ctx's error once ctx has ended.
func (m *Memory) Get(ctx context.Context, key string) ([]byte, time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}

	e, ok := m.cache().GetIfPresent(key)

	if !ok {
		return nil, 0, nil
	}

	ttl := time.Duration(e.deadline - m.clock.NowNano())

	if ttl <= 0 {
		return nil, 0, nil
	}

	return e.value, ttl, nil
}

// Put stores a copy of value under key for ttl. It fails with ctx's error once ctx has ended.
func (m *Memory) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	c := m.cache()

	if ttl <= 0 {
		c.Invalidate(key)

		return nil
	}

	c.Set(key, m.entry(value, ttl))

	return nil
}

// CompareAndSwap replaces key's value with a copy of value, for ttl, only when it holds old, as one Compute. It fails
// with ctx's error once ctx has ended.
func (m *Memory) CompareAndSwap(ctx context.Context, key string, old, value []byte, ttl time.Duration) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	var swapped bool

	m.cache().Compute(key, func(cur memoryEntry, found bool) (memoryEntry, otter.ComputeOp) {
		found = m.live(cur, found)

		if found != (old != nil) || (found && !bytes.Equal(cur.value, old)) {
			return cur, otter.CancelOp
		}

		swapped = true

		if value == nil || ttl <= 0 {
			return cur, otter.InvalidateOp
		}

		return m.entry(value, ttl), otter.WriteOp
	})

	return swapped, nil
}

// Increment adds by to the decimal integer key holds, keeping its deadline, as one Compute. It fails with ctx's error
// once ctx has ended.
func (m *Memory) Increment(ctx context.Context, key string, by int64) (int64, bool, error) {
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}

	var (
		n     int64
		found bool
		err   error
	)

	m.cache().Compute(key, func(cur memoryEntry, ok bool) (memoryEntry, otter.ComputeOp) {
		if !m.live(cur, ok) {
			return cur, otter.CancelOp
		}

		found = true

		n, err = increment(cur.value, by)
		if err != nil {
			return cur, otter.CancelOp
		}

		return memoryEntry{value: strconv.AppendInt(nil, n, 10), deadline: cur.deadline}, otter.WriteOp
	})

	return n, found, err
}

// Forget removes key. It fails with ctx's error once ctx has ended.
func (m *Memory) Forget(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	m.cache().Invalidate(key)

	return nil
}

// Flush removes every key. It fails with ctx's error once ctx has ended.
func (m *Memory) Flush(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	m.cache().InvalidateAll()

	return nil
}

// Close empties m. A write in flight as the app stops can land after it and survive into the next start.
func (m *Memory) Close(context.Context) error {
	if m.built.Load() {
		m.cache().InvalidateAll()
	}

	return nil
}

// live reports whether an entry otter found is within its deadline, as [Memory.Get] judges it, so a write racing its
// lapse can't find a value a read reports missing.
func (m *Memory) live(e memoryEntry, found bool) bool {
	return found && e.deadline > m.clock.NowNano()
}

// entry returns a copy of value with a deadline ttl from now, saturating at the clock's end, as otter does, so a
// lifetime near the largest duration (a way to say "forever") doesn't wrap into the past.
func (m *Memory) entry(value []byte, ttl time.Duration) memoryEntry {
	now := m.clock.NowNano()
	deadline := int64(math.MaxInt64)

	if int64(ttl) < math.MaxInt64-now {
		deadline = now + int64(ttl)
	}

	return memoryEntry{value: bytes.Clone(value), deadline: deadline}
}

// increment returns the decimal integer value holds plus by, failing with [ErrNotInteger] when value isn't one in
// canonical form or doesn't fit an int64, and [ErrOverflow] when the sum wouldn't fit an int64.
func increment(value []byte, by int64) (int64, error) {
	if !canonical(value) {
		return 0, ErrNotInteger
	}

	n, err := strconv.ParseInt(string(value), 10, 64)
	if err != nil {
		return 0, ErrNotInteger
	}

	if (by > 0 && n > math.MaxInt64-by) || (by < 0 && n < math.MinInt64-by) {
		return 0, ErrOverflow
	}

	return n + by, nil
}

// canonical reports whether value is a decimal integer in canonical form, the one Redis's INCRBY accepts: an optional
// "-", then "0" alone or digits not starting with "0", with no "+" and no spaces. strconv.ParseInt alone accepts "+5"
// and "007", which would make the memory store more lenient than a Redis one.
func canonical(value []byte) bool {
	digits := bytes.TrimPrefix(value, []byte("-"))

	if len(digits) == 0 || (digits[0] == '0' && len(value) != 1) {
		return false
	}

	for _, c := range digits {
		if c < '0' || c > '9' {
			return false
		}
	}

	return true
}
