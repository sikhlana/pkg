package cachetest

import (
	"context"
	"sync"
	"testing"
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/cache"
)

// name is the instance name the default cache takes on the fake, labelling its telemetry. Nothing declares it, so
// asking [cache.Caches.Cache] for it fails like any undeclared name.
const name = "cachetest"

// Fake is a [cache.Store] for app tests. It keeps values within the process, and across the app's stops, unlike
// [cache.Memory], until a test makes every store call fail with [Fake.Fail]. Under fx, [Fake.Option] makes it back the
// app's default cache. It's safe for concurrent use.
type Fake struct {
	memory *cache.Memory

	mu  sync.Mutex
	err error
}

// New returns a [Fake] for t, holding no values and failing nothing.
func New(t testing.TB) *Fake {
	t.Helper()

	return &Fake{memory: cache.NewMemory(cache.MemoryConfig{})}
}

// Option returns an fx option that decorates [cache.DefaultInstance] to an instance of the fake's own, on the fake, so
// the default [cache.Cache] keeps its values in the fake without the app's config or settings changing. The fake's
// instance is declared nowhere and the fake is registered as no store, so the declared instances, how the default
// resolves, each instance's store and the caches asked for by name, the resolved default's included, stay as they
// were; only the default cache moves. With several stores listed, the app's config still sets each declared
// instance's store, and every section in its store sections still needs its store's module listed.
//
// fx allows one decoration of a type per scope: an app decorating [cache.DefaultInstance] itself puts either decoration
// in an [fx.Module]. A decoration applies to its scope and beneath, so list Option at or above the scope listing
// [cache.Module].
func (f *Fake) Option() fx.Option {
	return fx.Decorate(func(cache.DefaultInstance) cache.DefaultInstance {
		return cache.DefaultInstance{Name: name, Store: f}
	})
}

// Fail makes every [Fake.Get], [Fake.Put], [Fake.CompareAndSwap], [Fake.Increment], [Fake.Forget] and [Fake.Flush]
// fail with err, changing nothing, until it's called again; Fail(nil) makes them work again. [Fake.Open] and
// [Fake.Close] never fail, so the app still starts and stops.
func (f *Fake) Fail(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
}

// Open does nothing: the fake is ready once built.
func (*Fake) Open(context.Context) error {
	return nil
}

// Get returns key's value and the lifetime it has left, as [cache.Memory.Get] does, unless [Fake.Fail] set an error.
func (f *Fake) Get(ctx context.Context, key string) ([]byte, time.Duration, error) {
	if err := f.failure(); err != nil {
		return nil, 0, err
	}

	return f.memory.Get(ctx, key)
}

// Put stores value under key for ttl, as [cache.Memory.Put] does, unless [Fake.Fail] set an error.
func (f *Fake) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if err := f.failure(); err != nil {
		return err
	}

	return f.memory.Put(ctx, key, value, ttl)
}

// CompareAndSwap replaces key's value when it holds old, as [cache.Memory.CompareAndSwap] does, unless [Fake.Fail] set
// an error.
func (f *Fake) CompareAndSwap(ctx context.Context, key string, old, value []byte, ttl time.Duration) (bool, error) {
	if err := f.failure(); err != nil {
		return false, err
	}

	return f.memory.CompareAndSwap(ctx, key, old, value, ttl)
}

// Increment adds by to the counter key holds, as [cache.Memory.Increment] does, unless [Fake.Fail] set an error.
func (f *Fake) Increment(ctx context.Context, key string, by int64) (int64, bool, error) {
	if err := f.failure(); err != nil {
		return 0, false, err
	}

	return f.memory.Increment(ctx, key, by)
}

// Forget removes key, unless [Fake.Fail] set an error.
func (f *Fake) Forget(ctx context.Context, key string) error {
	if err := f.failure(); err != nil {
		return err
	}

	return f.memory.Forget(ctx, key)
}

// Flush removes every key, unless [Fake.Fail] set an error.
func (f *Fake) Flush(ctx context.Context) error {
	if err := f.failure(); err != nil {
		return err
	}

	return f.memory.Flush(ctx)
}

// Close does nothing: the values stay.
func (*Fake) Close(context.Context) error {
	return nil
}

// failure returns the error [Fake.Fail] set.
func (f *Fake) failure() error {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.err
}
