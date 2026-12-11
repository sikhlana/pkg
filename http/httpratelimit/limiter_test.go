package httpratelimit_test

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/http/httpratelimit"
)

func TestUnconfiguredLimiterUsesTheDefault(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	l := a.limiters(t, httpratelimit.Config{Default: httpratelimit.LimitConfig{Every: time.Minute, Burst: 2}})
	exports := limiter(t, l, "exports")

	assert.Same(t, exports, limiter(t, l, "Exports"), "names match ignoring case")
	assert.Equal(t, 1, strings.Count(a.logs.String(), "limiter=exports"), "the name is logged once, before start")

	a.start(t)

	assert.Equal(t, 2, allow(t, exports, "203.0.113.7", 3))
}

func TestUnusedEntryIsReported(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	l := a.limiters(t, httpratelimit.Config{Limiters: map[string]httpratelimit.LimitConfig{
		"lgoin": {Every: time.Minute, Burst: 5},
		"login": {Every: time.Minute, Burst: 5},
	}})
	limiter(t, l, "login")

	a.start(t)

	out := a.logs.String()
	assert.Contains(t, out, "level=WARN")
	assert.Contains(t, out, "limiter=lgoin")
	assert.NotContains(t, out, "limiter=login")
}

func TestEntryOverridesTheDefault(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	l := a.limiters(t, httpratelimit.Config{
		Default:  httpratelimit.LimitConfig{Every: time.Minute, Burst: 60},
		Limiters: map[string]httpratelimit.LimitConfig{"Login": {Every: time.Minute, Burst: 5}},
	})
	login := limiter(t, l, "login")

	a.start(t)

	assert.Equal(t, 5, allow(t, login, "203.0.113.7", 6), "the sixth is refused")
	assert.NotContains(t, a.logs.String(), "limiter=login", "a configured limiter isn't logged")
}

func TestInvalidLimiterName(t *testing.T) {
	t.Parallel()

	l := newApp(t).limiters(t, httpratelimit.Config{})

	for _, name := range []string{"", "log in", "login:v2"} {
		_, err := l.Limiter(name)
		require.ErrorIs(t, err, httpratelimit.ErrInvalidName, "name %q", name)
	}
}

func TestKeysAreCountedApart(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	login := limiter(
		t,
		a.limiters(t, httpratelimit.Config{Default: httpratelimit.LimitConfig{Every: time.Minute, Burst: 1}}),
		"login",
	)

	a.start(t)

	assert.Equal(t, 1, allow(t, login, "203.0.113.7", 1))
	assert.Equal(t, 1, allow(t, login, "198.51.100.9", 1))
}

func TestReplicasShareABucket(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	cfg := httpratelimit.Config{Default: httpratelimit.LimitConfig{Every: time.Minute, Burst: 2}}
	first := limiter(t, a.limiters(t, cfg), "login")
	second := limiter(t, a.limiters(t, cfg), "login")

	a.start(t)

	assert.Equal(t, 1, allow(t, first, "203.0.113.7", 1))
	assert.Equal(t, 1, allow(t, second, "203.0.113.7", 1))
	assert.Equal(t, 0, allow(t, first, "203.0.113.7", 1), "the third is refused")
}

func TestLimitersKeepSeparateBuckets(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	l := a.limiters(t, httpratelimit.Config{Default: httpratelimit.LimitConfig{Every: time.Minute, Burst: 1}})
	login, exports := limiter(t, l, "login"), limiter(t, l, "exports")

	a.start(t)

	assert.Equal(t, 1, allow(t, login, "203.0.113.7", 1))
	assert.Equal(t, 1, allow(t, exports, "203.0.113.7", 1))
}

func TestUnknownStoreFails(t *testing.T) {
	t.Parallel()

	_, err := newApp(t).limiters(t, httpratelimit.Config{Store: "redis"}).Limiter("login")
	require.ErrorIs(t, err, cache.ErrUnknownName)
}

func TestBucketsLiveInTheNamedStore(t *testing.T) {
	t.Parallel()

	shared := cache.NewMemory(cache.MemoryConfig{})
	a := newApp(t, cache.NamedStore{Name: "limiter", Store: shared})
	login := limiter(t, a.limiters(t, httpratelimit.Config{
		Store:   "limiter",
		Default: httpratelimit.LimitConfig{Every: time.Minute},
	}), "login")
	memory, err := a.caches.Cache("memory")
	require.NoError(t, err)

	a.start(t)

	assert.Equal(t, 1, allow(t, login, "203.0.113.7", 1))

	// The default instance, memory, holds nothing: the bucket went to the named instance.
	require.NoError(t, memory.Flush(t.Context()))
	assert.Equal(t, 59, allow(t, login, "203.0.113.7", 59), "the bucket survives a flush of another instance")
	assert.Equal(t, 0, allow(t, login, "203.0.113.7", 1))
}

func TestRefusalOnAStaleLayerStaysRefused(t *testing.T) {
	t.Parallel()

	layer := newStaleLayer("shared")
	a := newApp(t,
		cache.NamedStore{Name: "shared", Store: cache.NewMemory(cache.MemoryConfig{})},
		cache.NamedStore{Name: "tiered", Store: layer},
	)
	limit := httpratelimit.LimitConfig{Every: 12 * time.Second, Burst: 5}
	throughLayer := limiter(t, a.limiters(t, httpratelimit.Config{Store: "tiered", Default: limit}), "login")
	beneath := limiter(t, a.limiters(t, httpratelimit.Config{Store: "shared", Default: limit}), "login")

	a.start(t)

	require.Equal(t, 1, allow(t, throughLayer, "203.0.113.7", 1), "the layer copies the bucket it wrote")
	require.Equal(t, 4, allow(t, beneath, "203.0.113.7", 4), "the bucket is exhausted beneath")
	require.Equal(t, 1, layer.stale(t), "the layer's copy is stale")

	assert.Equal(t, 0, allow(t, throughLayer, "203.0.113.7", 2), "both are refused")
	assert.Equal(t, int64(2), a.decisions(t)["login/limited"], "refused by the limit read beneath, not by contention")
}

func TestFloodOnOneKeyStaysLimited(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	login := limiter(t, a.limiters(t, httpratelimit.Config{
		Default: httpratelimit.LimitConfig{Every: time.Minute, Burst: 5},
	}), "login")

	a.start(t)

	allowed, refused := flood(t, login, 200)
	assert.LessOrEqual(t, allowed, int64(5))
	assert.Equal(t, int64(200), allowed+refused)
}

func TestConcurrentRequestsWithinTheBurstAreAllowed(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	login := limiter(t, a.limiters(t, httpratelimit.Config{
		Default: httpratelimit.LimitConfig{Every: time.Minute, Burst: 60},
	}), "login")

	a.start(t)

	allowed, _ := flood(t, login, 20)
	assert.Equal(t, int64(20), allowed)
	assert.Zero(t, a.decisions(t)["login/contended"])
}

func TestEndedContextStopsTheDecision(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	login := limiter(t, a.limiters(t, httpratelimit.Config{}), "login")

	a.start(t)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := login.Allow(ctx, "203.0.113.7")
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, int64(1), a.decisions(t)["login/error"])
	assert.NotContains(t, a.logs.String(), "level=WARN", "an ended request isn't a cache failure")
}

func TestEmptyKeyIsUnlimited(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	login := limiter(
		t,
		a.limiters(t, httpratelimit.Config{Default: httpratelimit.LimitConfig{Every: time.Minute, Burst: 1}}),
		"login",
	)

	a.start(t)

	for range 3 {
		d, err := login.Allow(t.Context(), "")
		require.NoError(t, err)
		assert.Equal(t, httpratelimit.Decision{Allowed: true}, d)
	}

	assert.Equal(t, map[string]int64{"login/unlimited": 3}, a.decisions(t))
}

// flood sends n requests for one key through l at once, returning how many were allowed and refused.
func flood(t *testing.T, l *httpratelimit.Limiter, n int) (int64, int64) {
	t.Helper()

	var (
		wg               sync.WaitGroup
		allowed, refused atomic.Int64
	)

	errs := make(chan error, n)

	for range n {
		wg.Go(func() {
			d, err := l.Allow(t.Context(), "203.0.113.7")

			errs <- err

			if d.Allowed {
				allowed.Add(1)
			} else {
				refused.Add(1)
			}
		})
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}

	return allowed.Load(), refused.Load()
}
