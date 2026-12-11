package cache_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/cache"
)

func TestModuleUnknownDefaultFailsWithoutTheCacheInjected(t *testing.T) {
	t.Parallel()

	err := fx.New(fx.NopLogger,
		cache.Module,
		fx.Supply(cache.Config{Default: "etcd", Memory: map[string]cache.MemoryConfig{"limiter": {}}}),
	).Err()

	require.ErrorIs(t, err, cache.ErrUnknownName)
	assert.Contains(t, err.Error(), "declared: discard, limiter, memory")
}

func TestModuleUnusedDefaultNeverOpened(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))

	app := fxtest.New(t,
		cache.Module,
		fx.Supply(cache.Config{Default: "mock"}),
		cache.ProvideStore("mock", func() cache.Store { return store }),
	)

	app.RequireStart()
	app.RequireStop()
}

func TestModuleDefaultMatchesWhateverItsCase(t *testing.T) {
	t.Parallel()

	var (
		c      *cache.Cache
		caches *cache.Caches
	)

	app := fxtest.New(t,
		cache.Module,
		fx.Supply(cache.Config{Default: "Limiter", Memory: map[string]cache.MemoryConfig{"limiter": {}}}),
		fx.Populate(&c, &caches),
	)

	app.RequireStart()
	defer app.RequireStop()

	assert.Same(t, c, mustCache(t, caches, "limiter"))
}

func TestModuleDefaultNameReturnsTheDefaultCache(t *testing.T) {
	t.Parallel()

	var (
		c      *cache.Cache
		caches *cache.Caches
	)

	app := fxtest.New(t, cache.Module, fx.Supply(cache.Config{Default: "memory"}), fx.Populate(&c, &caches))

	app.RequireStart()
	defer app.RequireStop()

	assert.Same(t, c, mustCache(t, caches, "memory"))
}

func TestModuleNamedCacheKeepsItsOwnValues(t *testing.T) {
	t.Parallel()

	var c *cache.Cache

	type consumer struct{ limiter *cache.Cache }

	var got consumer

	app := fxtest.New(t,
		cache.Module,
		fx.Supply(cache.Config{Default: "memory", Memory: map[string]cache.MemoryConfig{"limiter": {}}}),
		fx.Provide(func(caches *cache.Caches) (consumer, error) {
			limiter, err := caches.Cache("limiter")

			return consumer{limiter: limiter}, err
		}),
		fx.Populate(&c, &got),
	)

	app.RequireStart()
	defer app.RequireStop()

	require.NoError(t, got.limiter.Put(t.Context(), "k", "v", time.Minute))

	_, found, err := cache.Get[string](t.Context(), c, "k")
	require.NoError(t, err)
	assert.False(t, found, "the default cache doesn't read the limiter's values")
}

func TestModuleConsumerCacheOpensBeforeItsHooks(t *testing.T) {
	t.Parallel()

	var hookErr error

	app := fxtest.New(t,
		cache.Module,
		fx.Supply(cache.Config{Default: "memory", Memory: map[string]cache.MemoryConfig{"limiter": {}}}),
		fx.Invoke(func(lc fx.Lifecycle, caches *cache.Caches) error {
			limiter, err := caches.Cache("limiter")
			if err != nil {
				return err
			}

			lc.Append(fx.StartHook(func(ctx context.Context) {
				hookErr = limiter.Put(ctx, "k", "v", time.Minute)
			}))

			return nil
		}),
	)

	app.RequireStart()
	app.RequireStop()

	require.NoError(t, hookErr)
}
