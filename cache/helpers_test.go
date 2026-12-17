package cache_test

import (
	"bytes"
	"errors"
	"log/slog"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/cache"
)

// errStore is the failure tests make a mock store return.
var errStore = errors.New("store unreachable")

// startCache returns a started Cache over a fresh Memory, stopped when the test ends.
func startCache(t *testing.T) *cache.Cache {
	t.Helper()

	return startOn(t, cache.NewMemory(cache.MemoryConfig{}))
}

// startOn returns a started Cache over store, stopped when the test ends.
func startOn(t *testing.T, store cache.Store) *cache.Cache {
	t.Helper()

	return startWith(t, cache.Params{Store: store})
}

// startWith returns a Cache built from p, with a lifecycle of its own, started and stopped when the test ends.
func startWith(t *testing.T, p cache.Params) *cache.Cache {
	t.Helper()

	lc := fxtest.NewLifecycle(t)
	p.Lifecycle = lc

	c, err := cache.New(p)
	require.NoError(t, err)

	lc.RequireStart()
	t.Cleanup(lc.RequireStop)

	return c
}

// startMock returns a started Cache over a mock store, which is expected to be closed when the test ends.
func startMock(t *testing.T) (*cache.Cache, *MockStore) {
	t.Helper()

	ctrl := gomock.NewController(t)
	store := NewMockStore(ctrl)

	store.EXPECT().Open(gomock.Any()).Return(nil)
	store.EXPECT().Close(gomock.Any()).Return(nil)

	return startOn(t, store), store
}

// noStores is the store sections of an app listing no store besides memory and discard.
type noStores struct{}

// provideConfig gives Module cfg as the app's cache config.
func provideConfig[S any](cfg cache.Config[S]) fx.Option {
	return cache.ProvideConfig(func() cache.Config[S] { return cfg })
}

// fixed returns a store constructor whose factory gives every instance resolving to it s, from an empty section.
func fixed(s cache.Store) func() func(string, struct{}) cache.Store {
	return func() func(string, struct{}) cache.Store {
		return func(string, struct{}) cache.Store { return s }
	}
}

// startApp starts an app of opts, stopped when the test ends.
func startApp(t *testing.T, opts ...fx.Option) {
	t.Helper()

	app := fxtest.New(t, opts...)

	app.RequireStart()
	t.Cleanup(app.RequireStop)
}

// appErr returns the error building an app of opts.
func appErr(opts ...fx.Option) error {
	return fx.New(append([]fx.Option{fx.NopLogger}, opts...)...).Err()
}

// requireNoErrors fails the test for each error errs holds, once every goroutine sending to it has finished.
func requireNoErrors(t *testing.T, errs chan error) {
	t.Helper()

	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}
}

// logs is a logger's output, safe for concurrent use.
type logs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends p.
func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.buf.Write(p)
}

// String returns what was written so far.
func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.buf.String()
}

// logger returns a text logger writing to l.
func (l *logs) logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(l, nil))
}
