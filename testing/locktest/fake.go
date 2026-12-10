package locktest

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/lock"
)

// mode is the name [Fake.Option] registers the fake under, and selects.
const mode = "locktest"

// maxNameLength is the longest lock name lock accepts, in bytes.
const maxNameLength = 200

// Fake is a lock connector for app tests, and its own [lock.Store]. It locks within the process, as [lock.Local]
// does, until a test holds a name for another owner with [Fake.Hold] or makes the store fail with
// [Fake.Fail]. Under fx, [Fake.Option] puts it in place of whichever connector the app's mode selects. It's safe for
// concurrent use.
type Fake struct {
	t testing.TB

	mu     sync.Mutex
	leases map[string]fakeLease
	err    error
}

// fakeLease is a name's holder and when its lease ends, on the monotonic clock. A held lease is another owner's,
// taken by [Fake.Hold]: it never expires and no owner matches it.
type fakeLease struct {
	owner  string
	expiry time.Time
	held   bool
}

// New returns a [Fake] belonging to t, holding no names and failing nothing.
func New(t testing.TB) *Fake {
	t.Helper()

	return &Fake{t: t, leases: map[string]fakeLease{}}
}

// Option returns an fx option that registers the fake with [lock.ProvideConnector] and decorates [lock.Config] to
// select it, so it replaces whichever connector the app's mode selects without the app's config changing.
//
// fx allows one decoration of a type per scope: an app decorating [lock.Config] itself puts either decoration in an
// [fx.Module]. A decoration applies to its scope and beneath, so list Option at or above the scope listing
// [lock.Module].
func (f *Fake) Option() fx.Option {
	return fx.Options(
		lock.ProvideConnector(mode, func() lock.Connector { return f }),
		fx.Decorate(func(c lock.Config) lock.Config {
			c.Mode = mode

			return c
		}),
	)
}

// Hold marks name as held by another owner, taking it from whoever holds it, so every acquire of it reports not
// acquired, and a holder's refresh reports the lease lost, until [Fake.Free]. A name lock would reject before reaching
// the store fails the test, naming it, since the hold could never take effect.
func (f *Fake) Hold(name string) {
	f.t.Helper()

	if !validName(name) {
		assert.Failf(
			f.t,
			"invalid lock name",
			"locktest: holding %q: lock rejects the name before it reaches the store",
			name,
		)

		return
	}

	f.mu.Lock()
	f.leases[name] = fakeLease{held: true}
	f.mu.Unlock()
}

// Free ends a hold [Fake.Hold] made on name, leaving it free. It does nothing to a name that isn't held that way.
func (f *Fake) Free(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.leases[name].held {
		delete(f.leases, name)
	}
}

// Fail makes every [Fake.Acquire], [Fake.Refresh] and [Fake.Release] fail with err, changing nothing, until it's called
// again; Fail(nil) makes them work again. [Fake.Open] and [Fake.Close] never fail, so the app still starts and stops.
func (f *Fake) Fail(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
}

// Open returns f.
func (f *Fake) Open(context.Context) (lock.Store, error) {
	return f, nil
}

// Acquire takes name for owner when it's free, expired or already owner's. It fails with the error [Fake.Fail] set,
// and with ctx's error once ctx has ended.
func (f *Fake) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.failure(ctx); err != nil {
		return false, err
	}

	now := time.Now()

	if lease, ok := f.leases[name]; ok && !lease.takeableBy(now, owner) {
		return false, nil
	}

	f.leases[name] = fakeLease{owner: owner, expiry: now.Add(ttl)}

	return true, nil
}

// Refresh resets name's lease to ttl from now while owner holds it. It fails with the error [Fake.Fail] set, and with
// ctx's error once ctx has ended.
func (f *Fake) Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.failure(ctx); err != nil {
		return false, err
	}

	now := time.Now()

	if !f.holds(now, name, owner) {
		return false, nil
	}

	f.leases[name] = fakeLease{owner: owner, expiry: now.Add(ttl)}

	return true, nil
}

// Release frees name while owner holds it. It fails with the error [Fake.Fail] set, and with ctx's error once ctx has
// ended.
func (f *Fake) Release(ctx context.Context, name, owner string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.failure(ctx); err != nil {
		return false, err
	}

	if !f.holds(time.Now(), name, owner) {
		return false, nil
	}

	delete(f.leases, name)

	return true, nil
}

// Close does nothing: the leases and holds stay.
func (*Fake) Close(context.Context) error {
	return nil
}

// failure returns the error [Fake.Fail] set, else ctx's error. The caller holds f.mu.
func (f *Fake) failure(ctx context.Context) error {
	if f.err != nil {
		return f.err
	}

	return ctx.Err()
}

// holds reports whether owner holds an unexpired lease on name at now. The caller holds f.mu.
func (f *Fake) holds(now time.Time, name, owner string) bool {
	lease, ok := f.leases[name]

	return ok && !lease.held && lease.owner == owner && now.Before(lease.expiry)
}

// takeableBy reports whether an acquire by owner may take l at now: it isn't held, and it's owner's or has expired.
func (l fakeLease) takeableBy(now time.Time, owner string) bool {
	return !l.held && (l.owner == owner || !now.Before(l.expiry))
}

// validName reports whether lock accepts name: non-empty, at most maxNameLength bytes, and only ASCII letters,
// digits, "-", "_", "." and ":".
func validName(name string) bool {
	if name == "" || len(name) > maxNameLength {
		return false
	}

	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-', r == '_', r == '.', r == ':':
		default:
			return false
		}
	}

	return true
}
