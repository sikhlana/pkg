package cache_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/cache"
)

// errLoad is the failure tests make a loader return.
var errLoad = errors.New("report unavailable")

// ctxKey carries a value through a caller's context.
type ctxKey struct{}

// waitForWaiters blocks until n callers wait on the shared load of "k".
func waitForWaiters(t *testing.T, c *cache.Cache, n int) {
	t.Helper()

	require.Eventually(t, func() bool { return c.Waiters("k") == n }, 5*time.Second, time.Millisecond)
}

func TestRememberHitDoesNotCallTheLoader(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	require.NoError(t, c.Put(t.Context(), "k", "stored", time.Minute))

	v, err := cache.Remember(t.Context(), c, "k", time.Minute, func(context.Context) (string, error) {
		assert.Fail(t, "the loader runs on a hit")

		return "loaded", nil
	})
	require.NoError(t, err)
	assert.Equal(t, "stored", v)
}

func TestRememberMissStoresTheLoadedValue(t *testing.T) {
	t.Parallel()

	c := startCache(t)
	ctx := context.WithValue(t.Context(), ctxKey{}, "caller")

	v, err := cache.Remember(ctx, c, "k", time.Minute, func(ctx context.Context) (report, error) {
		assert.Equal(t, "caller", ctx.Value(ctxKey{}), "the load keeps the caller's values")

		return report{Name: "loaded"}, nil
	})
	require.NoError(t, err)
	assert.Equal(t, report{Name: "loaded"}, v)

	got, found, err := cache.Get[report](t.Context(), c, "k")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, v, got)
}

func TestRememberLoaderErrorStoresNothing(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	_, err := cache.Remember(t.Context(), c, "k", time.Minute, func(context.Context) (string, error) {
		return "", errLoad
	})
	require.ErrorIs(t, err, errLoad)

	found, err := c.Has(t.Context(), "k")
	require.NoError(t, err)
	assert.False(t, found)
}

func TestRememberUndecodableValueCountsAsMissing(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	require.NoError(t, c.Put(t.Context(), "k", "not a number", time.Minute))

	v, err := cache.Remember(t.Context(), c, "k", time.Minute, func(context.Context) (int, error) {
		return 7, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 7, v)

	got, _, err := cache.Get[int](t.Context(), c, "k")
	require.NoError(t, err)
	assert.Equal(t, 7, got)
}

func TestRememberFailedWriteStillReturnsTheValue(t *testing.T) {
	t.Parallel()

	var out logs

	ctrl := gomock.NewController(t)
	conn := NewMockConnector(ctrl)
	store := NewMockStore(ctrl)

	conn.EXPECT().Open(gomock.Any()).Return(store, nil)
	store.EXPECT().Close(gomock.Any()).Return(nil)
	store.EXPECT().Get(gomock.Any(), "k").Return(nil, time.Duration(0), nil).Times(2)
	store.EXPECT().Put(gomock.Any(), "k", []byte(`"loaded"`), time.Minute).Return(errStore).Times(2)

	c := startWith(t, cache.Params{Connector: conn, Logger: out.logger()})

	for range 2 {
		v, err := cache.Remember(t.Context(), c, "k", time.Minute, func(context.Context) (string, error) {
			return "loaded", nil
		})
		require.NoError(t, err)
		assert.Equal(t, "loaded", v)
	}

	assert.Equal(t, 1, strings.Count(out.String(), "storing loaded cache value"), "logged once per run of failures")
}

func TestConcurrentMissesShareOneLoad(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	var (
		calls   atomic.Int32
		wg      sync.WaitGroup
		release = make(chan struct{})
	)

	errs := make(chan error, 10)

	for range 10 {
		wg.Go(func() {
			v, err := cache.Remember(t.Context(), c, "k", time.Minute, func(context.Context) (string, error) {
				calls.Add(1)
				<-release

				return "loaded", nil
			})

			errs <- err

			assert.Equal(t, "loaded", v)
		})
	}

	waitForWaiters(t, c, 10)
	close(release)
	wg.Wait()
	requireNoErrors(t, errs)

	assert.Equal(t, int32(1), calls.Load())
}

func TestConcurrentMissesDecodeForThemselves(t *testing.T) {
	t.Parallel()

	c := startCache(t)
	release := make(chan struct{})
	load := func(ctx context.Context) (report, error) {
		<-release

		return report{Name: "loaded", Total: 3}, ctx.Err()
	}

	var wg sync.WaitGroup

	errs := make(chan error, 2)

	wg.Go(func() {
		v, err := cache.Remember(t.Context(), c, "k", time.Minute, load)

		errs <- err

		assert.Equal(t, report{Name: "loaded", Total: 3}, v)
	})

	waitForWaiters(t, c, 1)

	wg.Go(func() {
		v, err := cache.Remember(t.Context(), c, "k", time.Minute, func(context.Context) (map[string]any, error) {
			assert.Fail(t, "the second caller's loader runs")

			return nil, errLoad
		})

		errs <- err

		assert.Equal(t, "loaded", v["name"])
	})

	waitForWaiters(t, c, 2)
	close(release)
	wg.Wait()
	requireNoErrors(t, errs)
}

func TestCancelledCallerDoesNotFailTheOthers(t *testing.T) {
	t.Parallel()

	c := startCache(t)
	release := make(chan struct{})
	load := func(ctx context.Context) (string, error) {
		select {
		case <-release:
			return "loaded", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}

	first, cancel := context.WithCancel(t.Context())

	var wg sync.WaitGroup

	wg.Go(func() {
		_, err := cache.Remember(first, c, "k", time.Minute, load)
		assert.ErrorIs(t, err, context.Canceled)
	})

	errs := make(chan error, 1)

	wg.Go(func() {
		v, err := cache.Remember(t.Context(), c, "k", time.Minute, load)

		errs <- err

		assert.Equal(t, "loaded", v)
	})

	waitForWaiters(t, c, 2)
	cancel()
	waitForWaiters(t, c, 1)
	close(release)
	wg.Wait()
	requireNoErrors(t, errs)
}

func TestLoadNobodyWaitsForIsCancelled(t *testing.T) {
	t.Parallel()

	c := startCache(t)
	cancelled := make(chan struct{})
	load := func(ctx context.Context) (string, error) {
		<-ctx.Done()
		close(cancelled)

		return "", ctx.Err()
	}

	ctx, cancel := context.WithCancel(t.Context())

	var wg sync.WaitGroup

	for range 2 {
		wg.Go(func() {
			_, err := cache.Remember(ctx, c, "k", time.Minute, load)
			assert.ErrorIs(t, err, context.Canceled)
		})
	}

	waitForWaiters(t, c, 2)
	cancel()
	wg.Wait()

	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		assert.Fail(t, "the load's context isn't cancelled")
	}

	v, err := cache.Remember(t.Context(), c, "k", time.Minute, func(context.Context) (string, error) {
		return "fresh load", nil
	})
	require.NoError(t, err)
	assert.Equal(t, "fresh load", v, "the next caller starts a new load")
}

func TestRememberLoaderPanicFailsEveryCaller(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)
	c := startWith(t, cache.Params{Connector: cache.NewMemory(cache.MemoryConfig{}), TracerProvider: tel.tracer})
	release := make(chan struct{})
	load := func(context.Context) (string, error) {
		<-release
		panic("boom")
	}

	var wg sync.WaitGroup

	errs := make(chan error, 2)

	for range 2 {
		wg.Go(func() {
			_, err := cache.Remember(t.Context(), c, "k", time.Minute, load)

			errs <- err
		})
	}

	waitForWaiters(t, c, 2)
	close(release)
	wg.Wait()
	close(errs)

	for err := range errs {
		require.ErrorIs(t, err, cache.ErrLoaderPanic)
		assert.Contains(t, err.Error(), "boom")
		assert.Contains(t, err.Error(), "runtime/debug.Stack")
	}

	found, err := c.Has(t.Context(), "k")
	require.NoError(t, err)
	assert.False(t, found, "nothing is stored")

	ended := tel.spans.Ended()

	require.Len(t, ended, 1, "one load ran")
	assert.Equal(t, "cache.load", ended[0].Name())
	assert.Equal(t, codes.Error, ended[0].Status().Code)
	require.NotEmpty(t, ended[0].Events())
	assert.Contains(t, ended[0].Status().Description, "cache loader panicked")
}

// idKey carries a caller's identity through its context.
type idKey struct{}

func TestEachLoadRunsOnItsStartersContext(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	var (
		loads, foreign atomic.Int64
		wg             sync.WaitGroup
	)

	deadline := time.Now().Add(200 * time.Millisecond)

	for g := range 16 {
		wg.Go(func() {
			for i := 0; time.Now().Before(deadline); i++ {
				me := g*1_000_000 + i
				ctx := context.WithValue(t.Context(), idKey{}, me)

				// A lifetime of zero stores nothing, so every call misses and loads, sharing with concurrent callers.
				_, _ = cache.Remember(ctx, c, "k", 0, func(ctx context.Context) (int, error) {
					loads.Add(1)
					time.Sleep(50 * time.Microsecond)

					if ctx.Value(idKey{}) != me {
						foreign.Add(1)
					}

					return me, nil
				})
			}
		})
	}

	wg.Wait()

	assert.Positive(t, loads.Load())
	assert.Zero(t, foreign.Load(), "a load runs on the context of the caller whose loader it is")
}

func TestStoreAfterLoadOutlivesTheLastCaller(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)
	ctrl := gomock.NewController(t)
	conn := NewMockConnector(ctrl)
	store := NewMockStore(ctrl)
	ctx, cancel := context.WithCancel(t.Context())
	stored := make(chan error, 1)

	conn.EXPECT().Open(gomock.Any()).Return(store, nil)
	store.EXPECT().Close(gomock.Any()).Return(nil)
	store.EXPECT().Get(gomock.Any(), "k").Return(nil, time.Duration(0), nil)
	store.EXPECT().Put(gomock.Any(), "k", []byte("1"), time.Minute).DoAndReturn(
		func(wctx context.Context, _ string, _ []byte, _ time.Duration) error {
			// The caller gives up while the write is in flight, which cancels the flight's context.
			cancel()
			time.Sleep(20 * time.Millisecond)

			stored <- wctx.Err()

			return wctx.Err()
		})

	c := startWith(t, cache.Params{Connector: conn, MeterProvider: tel.meter})

	_, _ = cache.Remember(ctx, c, "k", time.Minute, func(context.Context) (int, error) { return 1, nil })

	require.NoError(t, <-stored, "the write's context isn't the flight's")
	assert.Empty(t, tel.writeFailures(t))
}
