package rediscache_test

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"math"
	"net"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/redis/rediscache"
	"go.saifmahmud.name/pkg/redis/redisclient"
	"go.saifmahmud.name/pkg/redis/redislock"
	"go.saifmahmud.name/pkg/testing/cachetest"
)

var _ cache.ManyStore = (*rediscache.Store)(nil)

func TestConformanceStandalone(t *testing.T) {
	t.Parallel()

	srv := startServer(t)

	// Each store gets a prefix of its own, so the flush case's second store keeps its key.
	cachetest.Conformance(t, func(t *testing.T) cache.Store {
		t.Helper()

		return newStore(t, rediscache.Params{
			Name:     instance,
			Config:   srv.config("conformance" + rand.Text()),
			Provider: redisclient.NewProvider(redisclient.ProviderParams{}),
		})
	})
}

func TestConformanceCluster(t *testing.T) {
	t.Parallel()

	nodes := startCluster(t)

	cachetest.Conformance(t, func(t *testing.T) cache.Store {
		t.Helper()

		return newStore(t, rediscache.Params{
			Name:     instance,
			Config:   clusterConfig(nodes, "conformance"+rand.Text()),
			Provider: redisclient.NewProvider(redisclient.ProviderParams{}),
		})
	})
}

func TestRacingAddsOnAClusterGiveOneWinner(t *testing.T) {
	t.Parallel()

	nodes := startCluster(t)
	s := open(t, clusterConfig(nodes, "race"), newRecorder())

	keys := []string{"nightly", "hourly", "rebuild", "migrate", "tenant-42", "digest", "rotate"}

	// The keys hash into every primary's slot ranges, as the cluster reports them, so a race runs on every node.
	raw := nodes[0].raw(t)

	reached := map[int]bool{}

	for _, key := range keys {
		reached[shardOf(t, raw, "race/cache/"+key)] = true
	}

	require.Len(t, reached, clusterNodes, "the race keys reach every node")

	for _, key := range keys {
		const racers = 16

		var wg sync.WaitGroup

		won := make(chan bool, racers)
		errs := make(chan error, racers)
		start := make(chan struct{})

		for i := range racers {
			wg.Go(func() {
				<-start

				ok, err := s.CompareAndSwap(t.Context(), key, nil, []byte(strconv.Itoa(i)), time.Minute)

				won <- ok

				errs <- err
			})
		}

		close(start)
		wg.Wait()
		close(won)
		close(errs)

		wins := 0

		for ok := range won {
			if ok {
				wins++
			}
		}

		for err := range errs {
			require.NoError(t, err)
		}

		assert.Equal(t, 1, wins, key)
	}
}

func TestPrefixesKeepServicesApart(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	billing := open(t, srv.config("billing"), newRecorder())
	search := open(t, srv.config("search"), newRecorder())

	require.NoError(t, billing.Put(t.Context(), "count", []byte("1"), time.Minute))
	require.NoError(t, search.Put(t.Context(), "count", []byte("2"), time.Minute))

	got, _, err := billing.Get(t.Context(), "count")
	require.NoError(t, err)
	assert.Equal(t, []byte("1"), got)

	got, _, err = search.Get(t.Context(), "count")
	require.NoError(t, err)
	assert.Equal(t, []byte("2"), got)

	raw := srv.raw(t)

	assert.Equal(t, "1", raw.Get(t.Context(), "billing/cache/count").Val())
	assert.Equal(t, "2", raw.Get(t.Context(), "search/cache/count").Val())
}

func TestACacheKeySparesALockOfTheSameName(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	s := open(t, srv.config("billing"), newRecorder())

	locks := redislock.New(redislock.Params{
		Config:   redislock.Config{KeyPrefix: "billing", Client: srv.config("billing").Client},
		Provider: redisclient.NewProvider(redisclient.ProviderParams{}),
	})
	require.NoError(t, locks.Open(t.Context()))

	t.Cleanup(func() { _ = locks.Close(context.WithoutCancel(t.Context())) })

	// A lock name may hold ":", so "cache:warm" names the lease a ":cache:" namespace would have put the value warm on.
	leases := map[string]string{"nightly": "nightly", "cache:warm": "warm"}

	for lease := range leases {
		ok, acquireErr := locks.Acquire(t.Context(), lease, "owner", time.Minute)
		require.NoError(t, acquireErr)
		require.True(t, ok, lease)
	}

	for lease, key := range leases {
		require.NoError(t, s.Put(t.Context(), key, []byte(`"report"`), time.Minute))

		ok, refreshErr := locks.Refresh(t.Context(), lease, "owner", time.Minute)
		require.NoError(t, refreshErr)
		assert.True(t, ok, "the put of %s leaves the lease %s held", key, lease)
	}

	require.NoError(t, s.Flush(t.Context()))

	for lease, key := range leases {
		got, _, getErr := s.Get(t.Context(), key)
		require.NoError(t, getErr)
		assert.Nil(t, got, "the flush removed the cache value %s", key)

		ok, refreshErr := locks.Refresh(t.Context(), lease, "owner", time.Minute)
		require.NoError(t, refreshErr)
		assert.True(t, ok, "the flush leaves the lease %s held", lease)
	}
}

func TestFlushDeletesOnlyThePrefixsKeys(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	billing := open(t, srv.config("billing"), newRecorder())
	search := open(t, srv.config("search"), newRecorder())
	raw := srv.raw(t)

	// More keys than one SCAN batch, so the flush walks the cursor.
	values := map[string][]byte{}

	for i := range 1200 {
		values["key-"+strconv.Itoa(i)] = []byte(strconv.Itoa(i))
	}

	require.NoError(t, billing.PutMany(t.Context(), values, time.Minute))
	require.NoError(t, search.Put(t.Context(), "count", []byte("2"), time.Minute))
	require.NoError(t, raw.Set(t.Context(), "billing:other", "kept", time.Minute).Err())

	require.NoError(t, billing.Flush(t.Context()))

	assert.Empty(t, raw.Keys(t.Context(), "billing/cache/*").Val(), "billing's values are gone")
	assert.Equal(t, "2", raw.Get(t.Context(), "search/cache/count").Val(), "search's value remains")
	assert.Equal(t, "kept", raw.Get(t.Context(), "billing:other").Val(), "a key outside the cache namespace remains")
}

func TestFlushReachesEveryPrimary(t *testing.T) {
	t.Parallel()

	nodes := startCluster(t)
	s := open(t, clusterConfig(nodes, "flush"), newRecorder())
	other := open(t, clusterConfig(nodes, "other"), newRecorder())
	raw := nodes[0].raw(t)

	keys := []string{"nightly", "hourly", "rebuild", "migrate", "tenant-42", "digest", "rotate"}
	reached := map[int]bool{}

	for _, key := range keys {
		reached[shardOf(t, raw, "flush/cache/"+key)] = true

		require.NoError(t, s.Put(t.Context(), key, []byte("1"), time.Minute))
		require.NoError(t, other.Put(t.Context(), key, []byte("2"), time.Minute))
	}

	require.Len(t, reached, clusterNodes, "the keys reach every node")
	require.NoError(t, s.Flush(t.Context()))

	entries, err := s.GetMany(t.Context(), keys)
	require.NoError(t, err)

	for i, e := range entries {
		assert.Nil(t, e.Value, keys[i])
	}

	entries, err = other.GetMany(t.Context(), keys)
	require.NoError(t, err)

	for i, e := range entries {
		assert.Equal(t, []byte("2"), e.Value, keys[i])
	}
}

func TestLifetimesRoundUpToWholeMilliseconds(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	rec := newRecorder()
	s := open(t, srv.config("expiry"), rec)
	raw := srv.raw(t)

	require.NoError(t, s.Put(t.Context(), "short", []byte("1"), 1500*time.Microsecond))

	set := rec.last(t, "set")

	assert.Equal(t, []any{"px", int64(2)}, set[len(set)-2:], "the key's expiry, in ms")
	assert.Eventually(t, func() bool {
		return raw.Exists(t.Context(), "expiry/cache/short").Val() == 0
	}, time.Second, time.Millisecond, "Redis expires the key")

	require.NoError(t, s.Put(t.Context(), "long", []byte("1"), 10*time.Second+500*time.Microsecond))

	left := raw.PTTL(t.Context(), "expiry/cache/long").Val()

	assert.LessOrEqual(t, left, 10001*time.Millisecond)
	assert.Greater(t, left, 9*time.Second)

	_, ttl, err := s.Get(t.Context(), "long")
	require.NoError(t, err)
	assert.LessOrEqual(t, ttl, 10001*time.Millisecond)
	assert.Greater(t, ttl, 9*time.Second, "Get reports Redis's own remaining lifetime")
}

func TestAKeyWithNoExpiryReportsTheLargestLifetime(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	s := open(t, srv.config("forever"), newRecorder())

	require.NoError(t, srv.raw(t).Set(t.Context(), "forever/cache/count", "1", 0).Err())

	got, ttl, err := s.Get(t.Context(), "count")
	require.NoError(t, err)
	assert.Equal(t, []byte("1"), got)
	assert.Equal(t, time.Duration(math.MaxInt64), ttl)

	entries, err := s.GetMany(t.Context(), []string{"count"})
	require.NoError(t, err)
	assert.Equal(t, []cache.Entry{{Value: []byte("1"), TTL: time.Duration(math.MaxInt64)}}, entries)
}

func TestTheLongestLifetimeIsKept(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	s := open(t, srv.config("longest"), newRecorder())

	require.NoError(t, s.Put(t.Context(), "count", []byte("1"), time.Duration(math.MaxInt64)))

	got, ttl, err := s.Get(t.Context(), "count")
	require.NoError(t, err)
	assert.Equal(t, []byte("1"), got)
	assert.Greater(t, ttl, 100*365*24*time.Hour)
}

func TestIncrementRefusesNonCanonicalIntegers(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	s := open(t, srv.config("canonical"), newRecorder())
	raw := srv.raw(t)

	for _, value := range []string{"+5", "007", " 5", "5 ", "abc", "1.5", "99999999999999999999"} {
		require.NoError(t, raw.Set(t.Context(), "canonical/cache/count", value, time.Minute).Err())

		_, _, err := s.Increment(t.Context(), "count", 1)

		require.ErrorIs(t, err, cache.ErrNotInteger, "%q", value)
		assert.Equal(t, value, raw.Get(t.Context(), "canonical/cache/count").Val(), "the value is unchanged")
	}

	require.NoError(
		t,
		raw.Set(t.Context(), "canonical/cache/count", strconv.FormatInt(math.MaxInt64, 10), time.Minute).Err(),
	)

	_, _, err := s.Increment(t.Context(), "count", 1)

	require.ErrorIs(t, err, cache.ErrOverflow)
}

func TestIncrementReturnsWhatTheStoreHolds(t *testing.T) {
	t.Parallel()

	s := open(t, startServer(t).config("exact"), newRecorder())

	// A Lua number is a double, which holds every integer only up to here.
	const exact = 1 << 53

	for name, tt := range map[string]struct{ from, by int64 }{
		"the last exact double":      {exact - 1, 1},
		"past it":                    {exact, 1},
		"past it, below zero":        {-exact, -1},
		"back towards it":            {exact + 4, -1},
		"past it in one step":        {1, exact},
		"a timestamp in nanoseconds": {1_798_567_200_123_456_789, 1},
		"up to the largest integer":  {math.MaxInt64 - 1, 1},
		"down to the smallest":       {math.MinInt64 + 1, -1},
	} {
		require.NoError(t, s.Put(t.Context(), "count", strconv.AppendInt(nil, tt.from, 10), time.Minute), name)

		n, found, err := s.Increment(t.Context(), "count", tt.by)
		require.NoError(t, err, name)
		require.True(t, found, name)
		assert.Equal(t, tt.from+tt.by, n, name)

		stored, _, err := s.Get(t.Context(), "count")
		require.NoError(t, err, name)
		assert.Equal(t, strconv.FormatInt(n, 10), string(stored), name)
	}
}

func TestIncrementKeepsTheExpiry(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	s := open(t, srv.config("counter"), newRecorder())

	ok, err := s.CompareAndSwap(t.Context(), "count", nil, []byte("1"), 200*time.Millisecond)
	require.NoError(t, err)
	require.True(t, ok)

	n, found, err := s.Increment(t.Context(), "count", 1)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, int64(2), n)

	time.Sleep(300 * time.Millisecond)

	got, _, err := s.Get(t.Context(), "count")
	require.NoError(t, err)
	assert.Nil(t, got, "the counter expired with its first lifetime")

	_, found, err = s.Increment(t.Context(), "count", 1)
	require.NoError(t, err)
	assert.False(t, found, "an increment creates nothing")
}

func TestGetManyFallsBackWhenRedisLosesTheScript(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	s := open(t, srv.config("noscript"), newRecorder())
	raw := srv.raw(t)

	require.NoError(t, s.Put(t.Context(), "a", []byte("1"), time.Minute))
	require.NoError(t, raw.ScriptFlush(t.Context()).Err())

	entries, err := s.GetMany(t.Context(), []string{"a", "b"})
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, []byte("1"), entries[0].Value)
	assert.Nil(t, entries[1].Value)
	assert.Zero(t, entries[1].TTL)
}

func TestOpenBuildsANamedClientAndPings(t *testing.T) {
	t.Parallel()

	srv := startServer(t, testcontainers.WithCmdArgs("--requirepass", "s3cret"))

	var logs syncBuffer

	// The Provider logs the password's load through the client's logger, which carries the name WithName gives it.
	rec := newRecorderWith(redisclient.ProviderParams{Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	cfg := srv.config("open")
	cfg.Client.Password = fileURI(t, "s3cret")
	s := newStore(t, rediscache.Params{Name: instance, Config: cfg, Provider: rec.provider()})

	assert.Zero(t, rec.builds.Load(), "building the store builds no client")

	require.NoError(t, s.Open(t.Context()))

	assert.Equal(t, int32(1), rec.builds.Load())
	assert.Contains(t, logs.String(), "redis password loaded")
	assert.Contains(t, logs.String(), "client=cache.app", "the client is named cache.<name>")
	assert.Contains(t, rec.names(), "ping", "open proves Redis answers")

	rec.mu.Lock()
	require.Len(t, rec.specs, 1)
	assert.Equal(t, cfg.Client, rec.specs[0].Config, "the client is built from the section's client config")
	assert.Zero(t, rec.specs[0].Settings, "the client runs at redisclient's default timeouts and connection lifetimes")
	rec.mu.Unlock()

	require.NoError(t, s.Close(t.Context()))
	require.ErrorContains(
		t,
		rec.client(t).Ping(t.Context()).Err(),
		"client is closed",
		"closing the store closes the client",
	)
}

// TestCallsReturnWhenACancelOnlyContextEnds runs its subtests one after another, each pausing Redis just before its
// call, so no pause can lapse while a subtest waits for a slot; it isn't parallel itself, as tparallel asks of a test
// whose subtests aren't.
func TestCallsReturnWhenACancelOnlyContextEnds(t *testing.T) {
	srv := startServer(t)
	s := open(t, srv.config("cancel"), newRecorder())
	raw := srv.raw(t)

	for name, call := range storeCalls(s) {
		t.Run(name, func(t *testing.T) {
			// A key under the prefix, so a flush has one to unlink.
			require.NoError(t, raw.Set(t.Context(), "cancel/cache/count", "1", time.Minute).Err())

			pauseWrites(t, raw)

			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)

			go func() { done <- call(ctx) }()

			time.AfterFunc(200*time.Millisecond, cancel)

			select {
			case err := <-done:
				require.ErrorIs(t, err, context.Canceled)
			case <-time.After(2 * time.Second):
				require.FailNow(t, "the call didn't return when its context was cancelled")
			}
		})
	}
}

// TestCallsReturnWhenTheirDeadlinePasses runs its subtests one after another, each pausing Redis just before its call,
// as TestCallsReturnWhenACancelOnlyContextEnds does.
func TestCallsReturnWhenTheirDeadlinePasses(t *testing.T) {
	srv := startServer(t)
	s := open(t, srv.config("deadline"), newRecorder())
	raw := srv.raw(t)

	for name, call := range storeCalls(s) {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, raw.Set(t.Context(), "deadline/cache/count", "1", time.Minute).Err())

			pauseWrites(t, raw)

			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()

			done := make(chan error, 1)

			go func() { done <- call(ctx) }()

			select {
			case err := <-done:
				require.ErrorIs(t, err, context.DeadlineExceeded)
			case <-time.After(2 * time.Second):
				require.FailNow(t, "the call didn't return when its deadline passed")
			}
		})
	}
}

func TestOpenReturnsWhenACancelOnlyContextEnds(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	s := newStore(t, rediscache.Params{
		Name: instance,
		Config: rediscache.Config{
			KeyPrefix: "billing",
			Client:    redisclient.Config{Topology: redisclient.Topology{Addrs: []string{silent(t)}}},
		},
		Provider: rec.provider(),
	})

	// A cancel-only context has no deadline, and a single node by default no socket timeout, so only Open's own wait
	// can end the ping of a Redis that never answers.
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- s.Open(ctx) }()

	time.AfterFunc(200*time.Millisecond, cancel)

	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
		require.ErrorContains(t, err, "pinging redis")
	case <-time.After(2 * time.Second):
		require.FailNow(t, "Open didn't return when its context was cancelled")
	}

	require.ErrorContains(
		t,
		rec.client(t).Ping(t.Context()).Err(),
		"client is closed",
		"a failed open closes its client",
	)
}

func TestUnreachableRedisFailsStartupWithinTheStartTimeout(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	a := app(t, rediscache.Config{
		KeyPrefix: "billing",
		Client:    redisclient.Config{Topology: redisclient.Topology{Addrs: []string{silent(t)}}},
	}, rec)

	require.NoError(t, a.Err())

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()

	began := time.Now()

	require.ErrorIs(t, a.Start(ctx), context.DeadlineExceeded)
	assert.Less(t, time.Since(began), 2*time.Second)

	// fx returns once the start context ends; the ping fails on that deadline too, and Open then closes the client.
	client := rec.client(t)

	assert.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.ErrorContains(c, client.Ping(t.Context()).Err(), "client is closed")
	}, 5*time.Second, 10*time.Millisecond, "a failed open closes its client")
}

func TestOpenFailsWhenRedisDoesntAnswerWithinItsContext(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	s := newStore(t, rediscache.Params{
		Name: instance,
		Config: rediscache.Config{
			KeyPrefix: "billing",
			Client:    redisclient.Config{Topology: redisclient.Topology{Addrs: []string{silent(t)}}},
		},
		Provider: rec.provider(),
	})

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()

	began := time.Now()
	err := s.Open(ctx)

	require.ErrorContains(t, err, "pinging redis")
	require.ErrorIs(t, err, context.DeadlineExceeded, "a start that ran out of time reads as one")
	assert.Less(t, time.Since(began), 2*time.Second, "the context bounds the ping")
	require.ErrorContains(
		t,
		rec.client(t).Ping(t.Context()).Err(),
		"client is closed",
		"a failed open closes its client",
	)
}

// replyError is an error reply Redis sent, as go-redis reports one.
type replyError string

// Error returns the reply.
func (e replyError) Error() string { return string(e) }

// RedisError marks it as a reply from Redis.
func (replyError) RedisError() {}

// stamped returns three get-script commands each failed with err, as go-redis leaves a pipeline's commands.
func stamped(t *testing.T, err error) []*goredis.Cmd {
	t.Helper()

	cmds := make([]*goredis.Cmd, 3)

	for i := range cmds {
		cmds[i] = goredis.NewCmd(t.Context())
		cmds[i].SetErr(err)
	}

	return cmds
}

func TestATransportErrorStampedOnEveryCommandFailsThePipeline(t *testing.T) {
	t.Parallel()

	ioTimeout := &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}

	assert.True(t, rediscache.PipelineFailed(stamped(t, ioTimeout), ioTimeout), "a timeout is the pipeline's")
	assert.True(
		t,
		rediscache.PipelineFailed(stamped(t, errors.New("connection reset")), errors.New("connection reset")),
	)
	assert.False(t, rediscache.PipelineFailed(stamped(t, goredis.Nil), goredis.Nil), "a missing key is the command's")

	// On a cluster, Exec returns the first failed command in the order they were added, so a missing key can come
	// before another node's timeout.
	mixed := stamped(t, goredis.Nil)
	mixed[1].SetErr(ioTimeout)

	assert.True(t, rediscache.PipelineFailed(mixed, goredis.Nil), "a timeout behind a missing key is the pipeline's")

	noScript := replyError("NOSCRIPT No matching script")

	assert.False(t, rediscache.PipelineFailed(stamped(t, noScript), noScript), "a reply is the command's")
}

func TestAValueInItsLastMillisecondReadsAsMissing(t *testing.T) {
	t.Parallel()

	cmd := goredis.NewCmd(t.Context())
	cmd.SetVal([]any{"1", int64(0)})

	value, ttl, err := rediscache.Entry(cmd, nil)

	require.NoError(t, err)
	assert.Nil(t, value, "as cache.Memory reports a value with no lifetime left")
	assert.Zero(t, ttl)
}

func TestANeverOpenedStoreFailsItsCallsAndClosesQuietly(t *testing.T) {
	t.Parallel()

	s := newStore(t,
		rediscache.Params{
			Name:     instance,
			Config:   rediscache.Config{KeyPrefix: "billing"},
			Provider: newRecorder().provider(),
		},
	)

	for name, call := range storeCalls(s) {
		require.NotPanics(t, func() { require.Error(t, call(t.Context()), name) }, name)
	}

	require.NotPanics(t, func() { require.NoError(t, s.Close(t.Context())) })
}
