package cache_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/cache"
)

func TestDiscardKeepsNothing(t *testing.T) {
	t.Parallel()

	var c *cache.Cache

	app := fxtest.New(t, cache.Module, fx.Supply(cache.Config{Default: "discard"}), fx.Populate(&c))

	app.RequireStart()
	defer app.RequireStop()

	ctx := t.Context()

	require.NoError(t, c.Put(ctx, "k", "v", time.Minute))

	_, found, err := cache.Get[string](ctx, c, "k")
	require.NoError(t, err)
	assert.False(t, found)

	added, err := c.Add(ctx, "k", "v", time.Minute)
	require.NoError(t, err)
	assert.True(t, added)

	n, err := c.IncrementOrAdd(ctx, "n", 3, time.Minute)
	require.NoError(t, err)
	assert.Equal(t, int64(3), n)

	_, found, err = c.Increment(ctx, "n", 1)
	require.NoError(t, err)
	assert.False(t, found)

	touched, err := c.Touch(ctx, "k", time.Minute)
	require.NoError(t, err)
	assert.False(t, touched)

	require.NoError(t, c.Forget(ctx, "k"))
	require.NoError(t, c.Flush(ctx))
}
