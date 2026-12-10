package cache_test

import (
	"bytes"
	"errors"
	"log/slog"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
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

// startOn returns a started Cache over conn, stopped when the test ends.
func startOn(t *testing.T, conn cache.Connector) *cache.Cache {
	t.Helper()

	return startWith(t, cache.Params{Connector: conn})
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
	conn := NewMockConnector(ctrl)
	store := NewMockStore(ctrl)

	conn.EXPECT().Open(gomock.Any()).Return(store, nil)
	store.EXPECT().Close(gomock.Any()).Return(nil)

	return startOn(t, conn), store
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
