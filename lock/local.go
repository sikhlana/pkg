package lock

import (
	"context"
	"sync"
	"time"

	"github.com/maypok86/otter/v2"
	"go.uber.org/fx"
)

// localName is the name [ProvideLocal] registers the local store under.
const localName = "local"

// ProvideLocal registers a [Local] as the store named local, for [Config.Mode] to select. [Module] registers no store
// itself, so an app that locks within one process lists it; with no other store registered, an unset mode selects it.
func ProvideLocal() fx.Option {
	return ProvideStore(localName, func() Store { return &Local{} })
}

// Local is the store [ProvideLocal] registers as local: leases in the process's memory, honouring the whole [Store]
// contract within the process and excluding nothing across processes. It's for tests, development and
// single-process tools. Its zero value is ready, opening it does nothing, and it's safe for concurrent use. Expired
// names are cleared by later acquires, so they don't accumulate in a long-lived process.
type Local struct {
	once   sync.Once
	leases *otter.Cache[string, localLease]
}

// localLease is a name's holder and the TTL its last write gave it; the cache expires the entry that long after the
// write. A lease whose TTL isn't positive is never stored.
type localLease struct {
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

// cache returns l's leases, building the cache on first use. It's unbounded, since an evicted lease would be a freed
// lock.
func (l *Local) cache() *otter.Cache[string, localLease] {
	l.once.Do(func() {
		l.leases = otter.Must(&otter.Options[string, localLease]{
			ExpiryCalculator: otter.ExpiryWritingFunc(func(e otter.Entry[string, localLease]) time.Duration {
				return e.Value.ttl
			}),
			Clock: monotonicClock{start: time.Now()},
			// Maintenance runs on the caller, so nothing runs in the background. Safe, since no Compute function
			// calls back into the cache and there's no OnDeletion.
			Executor: func(fn func()) { fn() },
		})
	})

	return l.leases
}

// Open does nothing: l's zero value is ready.
func (*Local) Open(context.Context) error {
	return nil
}

// Acquire takes name for owner when it's free, expired or already owner's, first clearing expired names. It fails
// with ctx's error once ctx has ended.
func (l *Local) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	c := l.cache()
	c.CleanUp()

	var taken bool

	c.Compute(name, func(old localLease, found bool) (localLease, otter.ComputeOp) {
		if found && old.owner != owner {
			return old, otter.CancelOp
		}

		taken = true

		return writeLease(owner, ttl)
	})

	return taken, nil
}

// Refresh resets name's lease to ttl from now while owner holds it. It fails with ctx's error once ctx has ended.
func (l *Local) Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	var refreshed bool

	l.cache().Compute(name, func(old localLease, found bool) (localLease, otter.ComputeOp) {
		if !found || old.owner != owner {
			return old, otter.CancelOp
		}

		refreshed = true

		return writeLease(owner, ttl)
	})

	return refreshed, nil
}

// Release frees name while owner holds it. It fails with ctx's error once ctx has ended.
func (l *Local) Release(ctx context.Context, name, owner string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	var released bool

	l.cache().Compute(name, func(old localLease, found bool) (localLease, otter.ComputeOp) {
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
func writeLease(owner string, ttl time.Duration) (localLease, otter.ComputeOp) {
	if ttl <= 0 {
		return localLease{}, otter.InvalidateOp
	}

	return localLease{owner: owner, ttl: ttl}, otter.WriteOp
}

// Close does nothing: the leases stay, so a [Local] reopened by another app keeps them.
func (*Local) Close(context.Context) error {
	return nil
}
