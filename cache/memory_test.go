package cache_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/config/configsize"
	"go.saifmahmud.name/pkg/config/configvalidator"
)

func TestMemoryFullBudgetEvicts(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{MaxSize: 1024})
	value := bytes.Repeat([]byte("v"), 100)

	for i := range 100 {
		require.NoError(t, m.Put(t.Context(), fmt.Sprintf("k%02d", i), value, time.Minute))
	}

	remaining := 0

	for i := range 100 {
		b, _, err := m.Get(t.Context(), fmt.Sprintf("k%02d", i))
		require.NoError(t, err)

		if b != nil {
			remaining++

			assert.Equal(t, value, b)
		}
	}

	assert.Less(t, remaining, 100)
}

func TestMemoryGetReportsRemainingLifetime(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{})

	require.NoError(t, m.Put(t.Context(), "k", []byte(`"v"`), time.Minute))

	b, ttl, err := m.Get(t.Context(), "k")
	require.NoError(t, err)
	assert.Equal(t, []byte(`"v"`), b)
	assert.LessOrEqual(t, ttl, time.Minute)
	assert.Greater(t, ttl, 59*time.Second)
}

func TestMemoryValueExpires(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{})

	require.NoError(t, m.Put(t.Context(), "k", []byte("1"), 50*time.Millisecond))

	time.Sleep(100 * time.Millisecond)

	b, ttl, err := m.Get(t.Context(), "k")
	require.NoError(t, err)
	assert.Nil(t, b)
	assert.Zero(t, ttl)
}

func TestMemoryPutKeepsACopy(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{})
	value := []byte(`"v"`)

	require.NoError(t, m.Put(t.Context(), "k", value, time.Minute))

	value[1] = 'x'

	b, _, err := m.Get(t.Context(), "k")
	require.NoError(t, err)
	assert.Equal(t, []byte(`"v"`), b)
}

func TestMemoryCompareAndSwap(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{})
	ctx := t.Context()

	swapped, err := m.CompareAndSwap(ctx, "k", nil, []byte("1"), time.Minute)
	require.NoError(t, err)
	assert.True(t, swapped, "a nil old matches a missing key")

	swapped, err = m.CompareAndSwap(ctx, "k", nil, []byte("2"), time.Minute)
	require.NoError(t, err)
	assert.False(t, swapped, "a nil old doesn't match a held key")

	swapped, err = m.CompareAndSwap(ctx, "k", []byte("3"), []byte("4"), time.Minute)
	require.NoError(t, err)
	assert.False(t, swapped, "another old doesn't match")

	swapped, err = m.CompareAndSwap(ctx, "k", []byte("1"), []byte("5"), time.Minute)
	require.NoError(t, err)
	assert.True(t, swapped)

	b, _, err := m.Get(ctx, "k")
	require.NoError(t, err)
	assert.Equal(t, []byte("5"), b)

	swapped, err = m.CompareAndSwap(ctx, "k", []byte("5"), nil, time.Minute)
	require.NoError(t, err)
	assert.True(t, swapped, "a nil value deletes")

	b, _, err = m.Get(ctx, "k")
	require.NoError(t, err)
	assert.Nil(t, b)

	swapped, err = m.CompareAndSwap(ctx, "k", []byte("5"), []byte("6"), time.Minute)
	require.NoError(t, err)
	assert.False(t, swapped, "an old value doesn't match a missing key")
}

func TestMemoryCompareAndSwapReplacesTheLifetime(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{})

	require.NoError(t, m.Put(t.Context(), "k", []byte("1"), time.Second))

	swapped, err := m.CompareAndSwap(t.Context(), "k", []byte("1"), []byte("2"), time.Minute)
	require.NoError(t, err)
	require.True(t, swapped)

	_, ttl, err := m.Get(t.Context(), "k")
	require.NoError(t, err)
	assert.Greater(t, ttl, 59*time.Second)
}

func TestMemoryIncrementKeepsTheLifetime(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{})

	require.NoError(t, m.Put(t.Context(), "k", []byte("5"), time.Second))

	time.Sleep(500 * time.Millisecond)

	n, found, err := m.Increment(t.Context(), "k", -7)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, int64(-2), n)

	b, ttl, err := m.Get(t.Context(), "k")
	require.NoError(t, err)
	assert.Equal(t, []byte("-2"), b)
	assert.LessOrEqual(t, ttl, 500*time.Millisecond, "the increment didn't renew the lifetime")

	assert.Eventually(t, func() bool {
		held, _, gerr := m.Get(t.Context(), "k")

		return gerr == nil && held == nil
	}, 5*time.Second, 10*time.Millisecond, "the counter expires with its first lifetime")
}

func TestMemoryIncrementMissing(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{})

	n, found, err := m.Increment(t.Context(), "k", 1)
	require.NoError(t, err)
	assert.False(t, found)
	assert.Zero(t, n)

	b, _, err := m.Get(t.Context(), "k")
	require.NoError(t, err)
	assert.Nil(t, b)
}

func TestMemoryIncrementFailures(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		value []byte
		by    int64
		want  error
	}{
		"string":        {value: []byte(`"v"`), by: 1, want: cache.ErrNotInteger},
		"float":         {value: []byte("1.5"), by: 1, want: cache.ErrNotInteger},
		"too big":       {value: []byte("99999999999999999999"), by: 1, want: cache.ErrNotInteger},
		"plus sign":     {value: []byte("+5"), by: 1, want: cache.ErrNotInteger},
		"leading zeros": {value: []byte("007"), by: 1, want: cache.ErrNotInteger},
		"negative zero": {value: []byte("-0"), by: 1, want: cache.ErrNotInteger},
		"leading space": {value: []byte(" 5"), by: 1, want: cache.ErrNotInteger},
		"empty":         {value: []byte(""), by: 1, want: cache.ErrNotInteger},
		"minus alone":   {value: []byte("-"), by: 1, want: cache.ErrNotInteger},
		"overflow":      {value: strconv.AppendInt(nil, math.MaxInt64, 10), by: 1, want: cache.ErrOverflow},
		"underflow":     {value: strconv.AppendInt(nil, math.MinInt64, 10), by: -1, want: cache.ErrOverflow},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			m := cache.NewMemory(cache.MemoryConfig{})

			require.NoError(t, m.Put(t.Context(), "k", tc.value, time.Minute))

			_, _, err := m.Increment(t.Context(), "k", tc.by)
			require.ErrorIs(t, err, tc.want)

			b, _, err := m.Get(t.Context(), "k")
			require.NoError(t, err)
			assert.Equal(t, tc.value, b, "the value is unchanged")
		})
	}
}

func TestMemoryIncrementCanonical(t *testing.T) {
	t.Parallel()

	for value, want := range map[string]int64{"0": 1, "-5": -4, "41": 42} {
		t.Run(value, func(t *testing.T) {
			t.Parallel()

			m := cache.NewMemory(cache.MemoryConfig{})

			require.NoError(t, m.Put(t.Context(), "k", []byte(value), time.Minute))

			n, found, err := m.Increment(t.Context(), "k", 1)
			require.NoError(t, err)
			assert.True(t, found)
			assert.Equal(t, want, n)
		})
	}
}

func TestMemoryForgetAndFlush(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{})
	ctx := t.Context()

	require.NoError(t, m.Put(ctx, "a", []byte("1"), time.Minute))
	require.NoError(t, m.Put(ctx, "b", []byte("2"), time.Minute))
	require.NoError(t, m.Forget(ctx, "a"))
	require.NoError(t, m.Forget(ctx, "missing"))

	b, _, err := m.Get(ctx, "a")
	require.NoError(t, err)
	assert.Nil(t, b)

	require.NoError(t, m.Flush(ctx))

	b, _, err = m.Get(ctx, "b")
	require.NoError(t, err)
	assert.Nil(t, b)
}

func TestMemoryEndedContext(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{})
	ctx, cancel := context.WithCancel(t.Context())

	cancel()

	_, _, err := m.Get(ctx, "k")
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, m.Put(ctx, "k", []byte("1"), time.Minute), context.Canceled)

	_, err = m.CompareAndSwap(ctx, "k", nil, []byte("1"), time.Minute)
	require.ErrorIs(t, err, context.Canceled)

	_, _, err = m.Increment(ctx, "k", 1)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, m.Forget(ctx, "k"), context.Canceled)
	require.ErrorIs(t, m.Flush(ctx), context.Canceled)
}

func TestMemoryRunsNothingInTheBackground(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{MaxSize: 1024})

	for i := range 100 {
		require.NoError(t, m.Put(t.Context(), strconv.Itoa(i), []byte("12345678"), time.Millisecond))
	}

	// otter starts a goroutine with every cache that returns at once without ticks, so a cache built by a parallel
	// test may show one briefly; one of m's that ran in the background would stay.
	assert.Eventually(t, func() bool {
		var stacks strings.Builder

		require.NoError(t, pprof.Lookup("goroutine").WriteTo(&stacks, 2))

		return !strings.Contains(stacks.String(), "created by github.com/maypok86/otter")
	}, 5*time.Second, 10*time.Millisecond)

	runtime.KeepAlive(m)
}

func TestMemoryNonPositiveBudgetMeansTheDefault(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{MaxSize: -1})

	require.NoError(t, m.Put(t.Context(), "k", []byte("1"), time.Minute))

	b, _, err := m.Get(t.Context(), "k")
	require.NoError(t, err)
	assert.Equal(t, []byte("1"), b)
}

func TestMemoryLapsedPutLeavesNoValue(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{})

	for i := range 2000 {
		key := strconv.Itoa(i)

		require.NoError(t, m.Put(t.Context(), key, []byte("1"), time.Nanosecond))

		added, err := m.CompareAndSwap(t.Context(), key, nil, []byte("2"), time.Minute)
		require.NoError(t, err)
		require.True(t, added, "a key whose lifetime lapsed is missing to an add, as to a read")
	}
}

func TestMemoryLapsedOverwriteLeavesNoValue(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{})

	for i := range 2000 {
		key := strconv.Itoa(i)

		require.NoError(t, m.Put(t.Context(), key, []byte("1"), time.Hour))
		require.NoError(t, m.Put(t.Context(), key, []byte("2"), time.Nanosecond))

		_, found, err := m.Increment(t.Context(), key, 1)
		require.NoError(t, err)
		require.False(t, found, "an overwrite whose lifetime lapsed doesn't keep the old lifetime")

		b, _, err := m.Get(t.Context(), key)
		require.NoError(t, err)
		require.Nil(t, b)
	}
}

func TestMemoryLongestLifetimeDoesNotWrap(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{})
	forever := time.Duration(math.MaxInt64)

	time.Sleep(time.Millisecond)

	require.NoError(t, m.Put(t.Context(), "put", []byte("1"), forever))

	b, ttl, err := m.Get(t.Context(), "put")
	require.NoError(t, err)
	assert.Equal(t, []byte("1"), b)
	assert.Greater(t, ttl, 100*365*24*time.Hour)

	added, err := m.CompareAndSwap(t.Context(), "add", nil, []byte("2"), forever)
	require.NoError(t, err)
	require.True(t, added)

	b, _, err = m.Get(t.Context(), "add")
	require.NoError(t, err)
	assert.Equal(t, []byte("2"), b, "an added value reads back")

	added, err = m.CompareAndSwap(t.Context(), "add", nil, []byte("3"), forever)
	require.NoError(t, err)
	assert.False(t, added, "an added value is held")

	n, found, err := m.Increment(t.Context(), "put", 1)
	require.NoError(t, err)
	assert.True(t, found, "a stored value is held")
	assert.Equal(t, int64(2), n)
}

// startModule starts an app over cache's Module, cfg and opts, stopped when the test ends.
func startModule(t *testing.T, cfg cache.Config, opts ...fx.Option) {
	t.Helper()

	app := fxtest.New(t, append([]fx.Option{cache.Module, fx.Supply(cfg)}, opts...)...)

	app.RequireStart()
	t.Cleanup(app.RequireStop)
}

func TestMemoryInstancesKeepTheirOwnBudgets(t *testing.T) {
	t.Parallel()

	var caches *cache.Caches

	startModule(t,
		cache.Config{Default: "memory", Memory: map[string]cache.MemoryConfig{"small": {MaxSize: 1024}, "big": {}}},
		fx.Populate(&caches),
		fx.Invoke(func(caches *cache.Caches) error {
			for _, name := range []string{"small", "big"} {
				if _, err := caches.Cache(name); err != nil {
					return err
				}
			}

			return nil
		}),
	)

	small, big := mustCache(t, caches, "small"), mustCache(t, caches, "big")

	value := strings.Repeat("v", 100)
	keys := make([]string, 100)

	for i := range keys {
		keys[i] = fmt.Sprintf("k%02d", i)

		require.NoError(t, small.Put(t.Context(), keys[i], value, time.Minute))
		require.NoError(t, big.Put(t.Context(), keys[i], value, time.Minute))
	}

	inSmall, err := cache.Many[string](t.Context(), small, keys)
	require.NoError(t, err)
	assert.Less(t, len(inSmall), 100)

	inBig, err := cache.Many[string](t.Context(), big, keys)
	require.NoError(t, err)
	assert.Len(t, inBig, 100)
}

func TestMemoryInstanceBudgetIsASize(t *testing.T) {
	t.Parallel()

	var budget configsize.Bytes

	require.NoError(t, budget.UnmarshalText([]byte("1KiB")))

	var c *cache.Cache

	startModule(t,
		cache.Config{Default: "limiter", Memory: map[string]cache.MemoryConfig{"limiter": {MaxSize: budget}}},
		fx.Populate(&c),
	)

	value := strings.Repeat("v", 100)
	keys := make([]string, 100)

	for i := range keys {
		keys[i] = fmt.Sprintf("k%02d", i)

		require.NoError(t, c.Put(t.Context(), keys[i], value, time.Minute))
	}

	remaining, err := cache.Many[string](t.Context(), c, keys)
	require.NoError(t, err)
	assert.Less(t, len(remaining), 100)

	for key, v := range remaining {
		assert.Equal(t, value, v, key)
	}
}

func TestMemoryInstanceNegativeBudgetFailsWhenUsed(t *testing.T) {
	t.Parallel()

	app := fx.New(fx.NopLogger,
		cache.Module,
		fx.Supply(cache.Config{Default: "limiter", Memory: map[string]cache.MemoryConfig{"limiter": {MaxSize: -1}}}),
		fx.Invoke(func(*cache.Cache) {}),
	)
	require.NoError(t, app.Err())

	err := app.Start(t.Context())

	require.Error(t, err)

	verr, ok := errors.AsType[*configvalidator.Error](err)
	require.True(t, ok)
	assert.Equal(t, "memory.limiter.max_size", verr.Key)
	assert.Equal(t, "opening cache store limiter: memory.limiter.max_size: fails gte=0", err.Error())
}

func TestMemoryInstanceNegativeBudgetUnusedFailsNothing(t *testing.T) {
	t.Parallel()

	startModule(t,
		cache.Config{Default: "memory", Memory: map[string]cache.MemoryConfig{"unused": {MaxSize: -1}}},
		fx.Invoke(func(*cache.Cache) {}),
	)
}

func TestMemoryInstanceNamedLikeABuiltIn(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"memory", "discard"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := fx.New(
				fx.NopLogger,
				cache.Module,
				fx.Supply(
					cache.Config{Default: "memory", Memory: map[string]cache.MemoryConfig{name: {MaxSize: 1024}}},
				),
			).Err()

			require.ErrorIs(t, err, cache.ErrDuplicateStore)
		})
	}
}

func TestMemoryBuiltInNeedsNoSection(t *testing.T) {
	t.Parallel()

	var c *cache.Cache

	startModule(t, cache.Config{Default: "memory"}, fx.Populate(&c))

	require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))

	v, found, err := cache.Get[string](t.Context(), c, "k")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "v", v)
}
