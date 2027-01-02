package lock_test

import (
	"bytes"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/lock"
)

// errStore is the failure tests make a mock store return.
var errStore = errors.New("store unreachable")

// startLocker returns a started Locker over a fresh Memory, stopped when the test ends.
func startLocker(t *testing.T) *lock.Locker {
	t.Helper()

	return startOn(t, &lock.Memory{})
}

// startOn returns a started Locker over store, stopped when the test ends.
func startOn(t *testing.T, store lock.Store) *lock.Locker {
	t.Helper()

	return startWith(t, lock.Params{Store: store})
}

// startWith returns a Locker built from p, with a lifecycle of its own, started and stopped when the test ends.
func startWith(t *testing.T, p lock.Params) *lock.Locker {
	t.Helper()

	lc := fxtest.NewLifecycle(t)
	p.Lifecycle = lc

	l, err := lock.New(p)
	require.NoError(t, err)

	lc.RequireStart()
	t.Cleanup(lc.RequireStop)

	return l
}

// startApp starts an app of lock's Module and opts, stopped when the test ends.
func startApp(t *testing.T, opts ...fx.Option) {
	t.Helper()

	app := fxtest.New(t, append([]fx.Option{lock.Module}, opts...)...)

	app.RequireStart()
	t.Cleanup(app.RequireStop)
}

// appErr returns what an app of lock's Module and opts fails with as it's built, or nil.
func appErr(opts ...fx.Option) error {
	return fx.New(append([]fx.Option{fx.NopLogger, lock.Module}, opts...)...).Err()
}

// requireExclusive takes the lock nightly through l, and fails the test unless it then refuses another handle.
func requireExclusive(t *testing.T, l *lock.Locker) {
	t.Helper()

	ok, err := l.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	ok, err = l.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	require.False(t, ok, "the store keeps the first lease")
}

// mockStore returns a mock store, expecting it to be opened and closed.
func mockStore(t *testing.T) *MockStore {
	t.Helper()

	store := NewMockStore(gomock.NewController(t))

	store.EXPECT().Open(gomock.Any()).Return(nil)
	store.EXPECT().Close(gomock.Any()).Return(nil)

	return store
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

// startMock returns a started Locker over a mock store, which is expected to be closed when the test ends.
func startMock(t *testing.T) (*lock.Locker, *MockStore) {
	t.Helper()

	store := mockStore(t)

	return startOn(t, store), store
}
