package locktest_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/lock"
	"go.saifmahmud.name/pkg/testing/locktest"
)

// var _ checks Fake is a connector and its own store.
var (
	_ lock.Connector = (*locktest.Fake)(nil)
	_ lock.Store     = (*locktest.Fake)(nil)
)

func TestFakeConformance(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the suite; TestConformanceLocal runs it under -short")
	}

	locktest.Conformance(t, func(t *testing.T) lock.Connector { return locktest.New(t) })
}

func TestFakeReplacesAppConnector(t *testing.T) {
	fake := locktest.New(t)
	locker := startApp(t, fake)

	ran, err := locker.Lock("nightly", time.Minute).Run(t.Context(), func(ctx context.Context) error {
		ok, probeErr := fake.Acquire(ctx, "nightly", "probe", time.Minute)
		require.NoError(t, probeErr)
		assert.False(t, ok, "the fake holds the name while the function runs")

		return nil
	})

	require.NoError(t, err)
	assert.True(t, ran)

	ok, err := fake.Acquire(t.Context(), "nightly", "probe", time.Minute)
	require.NoError(t, err)
	assert.True(t, ok, "the name is free after the run")
}

func TestFakeHold(t *testing.T) {
	fake := locktest.New(t)
	locker := startApp(t, fake)

	fake.Hold("nightly")

	called := false
	run := func(context.Context) error {
		called = true

		return nil
	}

	ran, err := locker.Lock("nightly", time.Minute).Run(t.Context(), run)
	require.NoError(t, err)
	assert.False(t, ran, "a run under a held name")
	assert.False(t, called, "the function under a held name")

	fake.Free("nightly")

	ran, err = locker.Lock("nightly", time.Minute).Run(t.Context(), run)
	require.NoError(t, err)
	assert.True(t, ran, "a run once the name is freed")
	assert.True(t, called, "the function once the name is freed")
}

func TestFakeHoldTakesTheNameFromItsHolder(t *testing.T) {
	fake := locktest.New(t)
	locker := startApp(t, fake)
	l := locker.Lock("nightly", time.Minute)

	ok, err := l.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	fake.Hold("nightly")

	ok, err = l.Refresh(t.Context())
	require.NoError(t, err)
	assert.False(t, ok, "the holder's refresh once another owner holds the name")
}

func TestFakeFreeLeavesAppLeases(t *testing.T) {
	fake := locktest.New(t)

	ok, err := fake.Acquire(t.Context(), "nightly", "app", time.Minute)
	require.NoError(t, err)
	require.True(t, ok)

	fake.Free("nightly")

	ok, err = fake.Refresh(t.Context(), "nightly", "app", time.Minute)
	require.NoError(t, err)
	assert.True(t, ok, "a lease Hold didn't make survives Free")
}

func TestFakeHoldRejectsInvalidNames(t *testing.T) {
	for _, name := range []string{"", "nightly job", strings.Repeat("a", 201)} {
		t.Run(fmt.Sprintf("%.20q", name), func(t *testing.T) {
			rec := &failRecorder{TB: t}
			fake := locktest.New(rec)

			fake.Hold(name)

			assert.True(t, rec.failed, "holding an invalid name")
			assert.Contains(t, rec.msg, "locktest: holding")

			ok, err := fake.Acquire(t.Context(), name, "app", time.Minute)
			require.NoError(t, err)
			assert.True(t, ok, "a rejected hold holds nothing")
		})
	}
}

func TestFakeFail(t *testing.T) {
	fake := locktest.New(t)
	locker := startApp(t, fake)
	errDown := errors.New("store down")

	fake.Fail(errDown)

	_, err := locker.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.ErrorIs(t, err, errDown)

	fake.Fail(nil)

	ok, err := locker.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.True(t, ok, "an acquire once the store works again")
}

func TestFakeFailChangesNothing(t *testing.T) {
	fake := locktest.New(t)
	locker := startApp(t, fake)
	errDown := errors.New("store down")
	l := locker.Lock("nightly", time.Minute)

	ok, err := l.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	fake.Fail(errDown)

	_, err = l.Refresh(t.Context())
	require.ErrorIs(t, err, errDown, "a refresh while the store fails")

	_, err = l.Release(t.Context())
	require.ErrorIs(t, err, errDown, "a release while the store fails")

	fake.Fail(nil)

	ok, err = locker.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.False(t, ok, "another handle acquiring a name whose refresh and release failed")
}

// startApp starts an app on lock's Module with its config selecting the local connector and fake's Option, stops it
// when t ends, and returns its Locker.
func startApp(t *testing.T, fake *locktest.Fake) *lock.Locker {
	t.Helper()

	var locker *lock.Locker

	app := fxtest.New(t,
		fx.Supply(lock.Config{Mode: "local"}),
		lock.Module,
		fake.Option(),
		fx.Populate(&locker),
	)

	app.RequireStart()
	t.Cleanup(app.RequireStop)

	return locker
}

// failRecorder is a testing.TB that records a failure instead of failing the real test.
type failRecorder struct {
	testing.TB

	failed bool
	msg    string
}

func (f *failRecorder) Errorf(format string, args ...any) {
	f.failed = true
	f.msg += fmt.Sprintf(format, args...)
}
