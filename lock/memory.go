package lock

import (
	"context"
	"sync"
	"time"

	"github.com/maypok86/otter/v2"
	"go.uber.org/fx"
)

// memoryName is the name [ProvideMemory] registers the memory store under.
const memoryName = "memory"

// ProvideMemory registers [Memory] as the store memory, for an app that may lock within one process. No store is
// registered unless the app lists one. It takes no settings: its section, which an app needn't name, is an empty struct.
func ProvideMemory() fx.Option {
	return ProvideStore(memoryName, func() func(struct{}) *Memory {
		return func(struct{}) *Memory { return &Memory{} }
	})
}

// Memory is the memory store: leases in the process's memory, honouring the whole [Store] contract within the process
// and excluding nothing across processes. It's for tests, development and single-process tools. Its zero value is ready,
// opening it does nothing, and it's safe for concurrent use. Expired names are cleared by later acquires, so they don't
// accumulate in a long-lived process.
type Memory struct {
	once   sync.Once
	leases *otter.Cache[string, memoryLease]
}

// memoryLease is a name's holder and the TTL its last write gave it; the cache expires the entry that long after the
// write. A lease whose TTL isn't positive is never stored.
type memoryLease struct {
	owner string
	ttl   time.Duration
}

// monotonicClock times leases on the monotonic clock, so a wall-clock step can't end or extend one. It gives no
// ticks, so the cache does no periodic clean-up; acquires clean it up instead.
type monotonicClock struct {
	start time.Time
}

func (c monotonicClock) NowNano() int64 {
	return int64(time.Since(c.start))
}

func (monotonicClock) Tick(time.Duration) <-chan time.Time {
	return nil
}

// cache returns m's leases, building the cache on first use. It's unbounded, since an evicted lease would be a freed
// lock.
func (m *Memory) cache() *otter.Cache[string, memoryLease] {
	m.once.Do(func() {
		m.leases = otter.Must(&otter.Options[string, memoryLease]{
			ExpiryCalculator: otter.ExpiryWritingFunc(func(e otter.Entry[string, memoryLease]) time.Duration {
				return e.Value.ttl
			}),
			Clock: monotonicClock{start: time.Now()},
			// Maintenance runs on the caller, so nothing runs in the background. Safe, since no Compute function
			// calls back into the cache and there's no OnDeletion.
			Executor: func(fn func()) { fn() },
		})
	})

	return m.leases
}

// Open does nothing: m's zero value is ready.
func (*Memory) Open(context.Context) error {
	return nil
}

// Acquire takes name for owner when it's free, expired or already owner's, first clearing expired names. It fails
// with ctx's error once ctx has ended.
func (m *Memory) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	c := m.cache()
	c.CleanUp()

	var taken bool

	c.Compute(name, func(old memoryLease, found bool) (memoryLease, otter.ComputeOp) {
		if found && old.owner != owner {
			return old, otter.CancelOp
		}

		taken = true

		return writeLease(owner, ttl)
	})

	return taken, nil
}

// Refresh resets name's lease to ttl from now while owner holds it. It fails with ctx's error once ctx has ended.
func (m *Memory) Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	var refreshed bool

	m.cache().Compute(name, func(old memoryLease, found bool) (memoryLease, otter.ComputeOp) {
		if !found || old.owner != owner {
			return old, otter.CancelOp
		}

		refreshed = true

		return writeLease(owner, ttl)
	})

	return refreshed, nil
}

// Release frees name while owner holds it. It fails with ctx's error once ctx has ended.
func (m *Memory) Release(ctx context.Context, name, owner string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	var released bool

	m.cache().Compute(name, func(old memoryLease, found bool) (memoryLease, otter.ComputeOp) {
		if !found || old.owner != owner {
			return old, otter.CancelOp
		}

		released = true

		return old, otter.InvalidateOp
	})

	return released, nil
}

// writeLease stores owner's lease for ttl, or drops the name for a ttl that isn't positive: otter would keep the
// entry's deadline for one, and a lease expiring at once is no lease.
func writeLease(owner string, ttl time.Duration) (memoryLease, otter.ComputeOp) {
	if ttl <= 0 {
		return memoryLease{}, otter.InvalidateOp
	}

	return memoryLease{owner: owner, ttl: ttl}, otter.WriteOp
}

// Close does nothing: the leases stay, so a [Memory] reopened by another app keeps them.
func (*Memory) Close(context.Context) error {
	return nil
}
