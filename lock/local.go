package lock

import (
	"context"
	"sync"
	"time"
)

// Local is the connector [Module] registers as local: a store in the process's memory, honouring the whole [Store]
// contract within the process and excluding nothing across processes. It's for tests, development and
// single-process tools. Its zero value is ready, it's its own [Store], and it's safe for concurrent use.
type Local struct {
	mu     sync.Mutex
	leases map[string]localLease
}

// localLease is a name's holder and when its lease ends, on the monotonic clock.
type localLease struct {
	owner  string
	expiry time.Time
}

// Open returns l.
func (l *Local) Open(context.Context) (Store, error) {
	return l, nil
}

// Acquire takes name for owner when it's free, expired or already owner's, first dropping every expired lease, so
// names don't accumulate in a long-lived process. It fails with ctx's error once ctx has ended.
func (l *Local) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	// Read after the lock, so a call that waited for it judges expiry by the time it runs.
	now := time.Now()

	for n, lease := range l.leases {
		if !now.Before(lease.expiry) {
			delete(l.leases, n)
		}
	}

	if lease, ok := l.leases[name]; ok && lease.owner != owner {
		return false, nil
	}

	if l.leases == nil {
		l.leases = map[string]localLease{}
	}

	l.leases[name] = localLease{owner: owner, expiry: now.Add(ttl)}

	return true, nil
}

// Refresh resets name's lease to ttl from now while owner holds it. It fails with ctx's error once ctx has ended.
func (l *Local) Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	// Read after the lock, so a call that waited for it judges expiry by the time it runs.
	now := time.Now()

	if !l.holds(now, name, owner) {
		return false, nil
	}

	l.leases[name] = localLease{owner: owner, expiry: now.Add(ttl)}

	return true, nil
}

// Release frees name while owner holds it. It fails with ctx's error once ctx has ended.
func (l *Local) Release(ctx context.Context, name, owner string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	// Read after the lock, so a call that waited for it judges expiry by the time it runs.
	now := time.Now()

	if !l.holds(now, name, owner) {
		return false, nil
	}

	delete(l.leases, name)

	return true, nil
}

// Close does nothing: the leases stay, so a [Local] reopened by another app keeps them.
func (*Local) Close(context.Context) error {
	return nil
}

// holds reports whether owner holds an unexpired lease on name at now. The caller holds l.mu.
func (l *Local) holds(now time.Time, name, owner string) bool {
	lease, ok := l.leases[name]

	return ok && lease.owner == owner && now.Before(lease.expiry)
}
