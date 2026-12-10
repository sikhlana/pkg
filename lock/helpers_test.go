package lock_test

import (
	"bytes"
	"errors"
	"log/slog"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/lock"
)

// errStore is the failure tests make a mock store return.
var errStore = errors.New("store unreachable")

// startLocker returns a started Locker over a fresh Local, stopped when the test ends.
func startLocker(t *testing.T) *lock.Locker {
	t.Helper()

	return startOn(t, &lock.Local{})
}

// startOn returns a started Locker over conn, stopped when the test ends.
func startOn(t *testing.T, conn lock.Connector) *lock.Locker {
	t.Helper()

	return startWith(t, lock.Params{Connector: conn})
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

// mockStore returns a mock store and a connector that opens it, expecting it to be closed.
func mockStore(t *testing.T) (*MockConnector, *MockStore) {
	t.Helper()

	ctrl := gomock.NewController(t)
	conn := NewMockConnector(ctrl)
	store := NewMockStore(ctrl)

	conn.EXPECT().Open(gomock.Any()).Return(store, nil)
	store.EXPECT().Close(gomock.Any()).Return(nil)

	return conn, store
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

	conn, store := mockStore(t)

	return startOn(t, conn), store
}
