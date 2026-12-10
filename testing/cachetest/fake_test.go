package cachetest_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/testing/cachetest"
)

// var _ checks Fake is a connector and its own store.
var (
	_ cache.Connector = (*cachetest.Fake)(nil)
	_ cache.Store     = (*cachetest.Fake)(nil)
)

func TestFakeConformance(t *testing.T) {
	cachetest.Conformance(t, func(t *testing.T) cache.Connector { return cachetest.New(t) })
}

func TestFakeReplacesAppStore(t *testing.T) {
	fake := cachetest.New(t)
	c := startApp(t, fake)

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

func TestFakeFail(t *testing.T) {
	fake := cachetest.New(t)
	c := startApp(t, fake)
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

// startApp starts an app on cache's Module with its config selecting the memory store and fake's Option, stops it
// when t ends, and returns its Cache.
func startApp(t *testing.T, fake *cachetest.Fake) *cache.Cache {
	t.Helper()

	var c *cache.Cache

	app := fxtest.New(t,
		fx.Supply(cache.Config{Mode: "memory"}),
		cache.Module,
		fake.Option(),
		fx.Populate(&c),
	)

	app.RequireStart()
	t.Cleanup(app.RequireStop)

	return c
}
