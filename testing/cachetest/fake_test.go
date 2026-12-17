package cachetest_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/testing/cachetest"
)

// var _ checks Fake is a store.
var _ cache.Store = (*cachetest.Fake)(nil)

func TestFakeConformance(t *testing.T) {
	cachetest.Conformance(t, func(t *testing.T) cache.Store { return cachetest.New(t) })
}

func TestFakeReplacesAppStore(t *testing.T) {
	fake := cachetest.New(t)
	c := startOnFake(t, fake)

	require.NoError(t, c.Put(t.Context(), "report", "monthly", time.Minute))

	value, ttl, err := fake.Get(t.Context(), "report")
	require.NoError(t, err)
	assert.JSONEq(t, `"monthly"`, string(value), "the fake holds what the app put")
	assert.Positive(t, ttl, "the lifetime of what the app put")

	require.NoError(t, fake.Put(t.Context(), "count", []byte("41"), time.Minute))

	n, found, err := c.Increment(t.Context(), "count", 1)
	require.NoError(t, err)
	assert.True(t, found, "the app reads what the fake holds")
	assert.Equal(t, int64(42), n)
}

func TestFakeBacksTheDefaultTheSettingsName(t *testing.T) {
	fake := cachetest.New(t)

	var c *cache.Cache

	startApp(t,
		cache.Module, cache.ProvideMemory(),
		cache.ProvideInstance("sessions"), cache.ProvideInstance("limiter"),
		cache.WithSettings(cache.Settings{Default: "sessions"}),
		fake.Option(),
		fx.Populate(&c),
	)

	require.NoError(t, c.Put(t.Context(), "report", "monthly", time.Minute))

	value, _, err := fake.Get(t.Context(), "report")
	require.NoError(t, err)
	assert.JSONEq(t, `"monthly"`, string(value), "the default cache keeps its values in the fake")
}

func TestFakeLeavesCachesAskedForByNameReal(t *testing.T) {
	fake := cachetest.New(t)

	var sessions *cache.Cache

	startApp(t,
		cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"),
		cache.WithSettings(cache.Settings{Default: "sessions"}),
		fake.Option(),
		populateNamed("sessions", &sessions),
	)

	require.NoError(t, sessions.Put(t.Context(), "report", "monthly", time.Minute))

	value, found, err := cache.Get[string](t.Context(), sessions, "report")
	require.NoError(t, err)
	assert.True(t, found, "the cache named sessions keeps its values in its own store")
	assert.Equal(t, "monthly", value)

	held, _, err := fake.Get(t.Context(), "report")
	require.NoError(t, err)
	assert.Nil(t, held, "the fake doesn't hold what the cache named sessions put")
}

func TestFakeLeavesOtherInstancesChoicesAlone(t *testing.T) {
	fake := cachetest.New(t)

	var sessions *cache.Cache

	startApp(t,
		cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"),
		cache.ProvideConfig(func() cache.Config[struct{}] {
			return cache.Config[struct{}]{"sessions": {Memory: cache.MemoryConfig{MaxSize: 1024}}}
		}),
		fake.Option(),
		populateNamed("sessions", &sessions),
	)

	value := strings.Repeat("v", 100)
	keys := make([]string, 100)

	for i := range keys {
		keys[i] = fmt.Sprintf("k%02d", i)

		require.NoError(t, sessions.Put(t.Context(), keys[i], value, time.Minute))
	}

	kept, err := cache.Many[string](t.Context(), sessions, keys)
	require.NoError(t, err)
	assert.Less(t, len(kept), 100, "sessions, with no store set, resolved to memory and its 1KiB budget")
}

func TestFakeFail(t *testing.T) {
	fake := cachetest.New(t)
	c := startOnFake(t, fake)
	errDown := errors.New("store down")

	require.NoError(t, c.Put(t.Context(), "report", "monthly", time.Minute))

	fake.Fail(errDown)

	_, _, err := cache.Get[string](t.Context(), c, "report")
	require.ErrorIs(t, err, errDown, "a read while the store fails")

	err = c.Put(t.Context(), "report", "weekly", time.Minute)
	require.ErrorIs(t, err, errDown, "a write while the store fails")

	_, err = c.Add(t.Context(), "other", "value", time.Minute)
	require.ErrorIs(t, err, errDown, "an add while the store fails")

	_, _, err = c.Increment(t.Context(), "count", 1)
	require.ErrorIs(t, err, errDown, "an increment while the store fails")

	require.ErrorIs(t, c.Forget(t.Context(), "report"), errDown, "a removal while the store fails")
	require.ErrorIs(t, c.Flush(t.Context()), errDown, "a flush while the store fails")

	fake.Fail(nil)

	value, found, err := cache.Get[string](t.Context(), c, "report")
	require.NoError(t, err)
	assert.True(t, found, "a value kept while the store failed")
	assert.Equal(t, "monthly", value, "a failed write changed nothing")
}

// startApp starts an app of opts, stops it when t ends.
func startApp(t *testing.T, opts ...fx.Option) {
	t.Helper()

	app := fxtest.New(t, opts...)

	app.RequireStart()
	t.Cleanup(app.RequireStop)
}

// startOnFake starts an app on cache's Module with the memory store, the one instance sessions, no default set, and
// fake's Option, stops it when t ends, and returns its default Cache.
func startOnFake(t *testing.T, fake *cachetest.Fake) *cache.Cache {
	t.Helper()

	var c *cache.Cache

	startApp(t, cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"), fake.Option(), fx.Populate(&c))

	return c
}

// populateNamed sets *c to the cache Caches hands out under name, asked for before the app starts.
func populateNamed(name string, c **cache.Cache) fx.Option {
	return fx.Invoke(func(caches *cache.Caches) error {
		named, err := caches.Cache(name)
		*c = named

		return err
	})
}
