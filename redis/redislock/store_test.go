package redislock_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"

	"go.saifmahmud.name/pkg/lock"
	"go.saifmahmud.name/pkg/redis/redisclient"
	"go.saifmahmud.name/pkg/redis/redislock"
	"go.saifmahmud.name/pkg/testing/locktest"
)

var _ lock.Store = (*redislock.Store)(nil)

func TestConformanceStandalone(t *testing.T) {
	t.Parallel()

	srv := startServer(t)

	locktest.Conformance(t, func(*testing.T) lock.Store {
		return redislock.New(redislock.Params{
			Config:   srv.config("conformance"),
			Provider: redisclient.NewProvider(redisclient.ProviderParams{}),
		})
	})
}

func TestConformanceCluster(t *testing.T) {
	t.Parallel()

	nodes := startCluster(t)

	locktest.Conformance(t, func(*testing.T) lock.Store {
		return redislock.New(redislock.Params{
			Config:   clusterConfig(nodes, "conformance"),
			Provider: redisclient.NewProvider(redisclient.ProviderParams{}),
		})
	})
}

func TestRacingOwnersOnAClusterGiveOneWinner(t *testing.T) {
	t.Parallel()

	nodes := startCluster(t)
	s := open(t, clusterConfig(nodes, "race"), newRecorder())

	names := []string{"nightly", "hourly", "rebuild", "migrate", "sync:tenant-42", "digest", "rotate"}

	// The names' keys hash into every primary's slot ranges, as the cluster reports them, so a race runs on every node.
	raw := nodes[0].raw(t)

	reached := map[int]bool{}

	for _, name := range names {
		reached[shardOf(t, raw, "race:"+name)] = true
	}

	require.Len(t, reached, clusterNodes, "the race names reach every node")

	for _, name := range names {
		const owners = 16

		var wg sync.WaitGroup

		won := make(chan bool, owners)
		errs := make(chan error, owners)
		start := make(chan struct{})

		for i := range owners {
			wg.Go(func() {
				<-start

				ok, err := s.Acquire(t.Context(), name, "owner-"+strconv.Itoa(i), time.Minute)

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

		assert.Equal(t, 1, wins, name)
	}
}

func TestPrefixesKeepServicesApart(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	billing := open(t, srv.config("billing"), newRecorder())
	search := open(t, srv.config("search"), newRecorder())

	ok, err := billing.Acquire(t.Context(), "nightly", "billing-owner", time.Minute)
	require.NoError(t, err)
	assert.True(t, ok)

	ok, err = search.Acquire(t.Context(), "nightly", "search-owner", time.Minute)
	require.NoError(t, err)
	assert.True(t, ok, "another service's prefix holds its own nightly")

	raw := srv.raw(t)

	assert.Equal(t, "billing-owner", raw.Get(t.Context(), "billing:nightly").Val())
	assert.Equal(t, "search-owner", raw.Get(t.Context(), "search:nightly").Val())
}

func TestSubMillisecondRemainderRoundsUp(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	rec := newRecorder()
	s := open(t, srv.config("expiry"), rec)
	raw := srv.raw(t)

	ok, err := s.Acquire(t.Context(), "short", "owner", 1500*time.Microsecond)
	require.NoError(t, err)
	require.True(t, ok)

	assert.Equal(t, int64(2), rec.lastTTL(t), "the key's expiry, in ms")
	assert.Eventually(t, func() bool {
		return raw.Exists(t.Context(), "expiry:short").Val() == 0
	}, time.Second, time.Millisecond, "Redis expires the key")
}

func TestRedisKeepsTheRoundedTTL(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	rec := newRecorder()
	s := open(t, srv.config("expiry"), rec)
	raw := srv.raw(t)

	ok, err := s.Acquire(t.Context(), "long", "owner", 10*time.Second+500*time.Microsecond)
	require.NoError(t, err)
	require.True(t, ok)

	assert.Equal(t, int64(10001), rec.lastTTL(t), "the acquire's TTL, in ms")

	left := raw.PTTL(t.Context(), "expiry:long").Val()

	assert.LessOrEqual(t, left, 10001*time.Millisecond)
	assert.Greater(t, left, 9*time.Second)

	ok, err = s.Refresh(t.Context(), "long", "owner", 20*time.Second+time.Nanosecond)
	require.NoError(t, err)
	require.True(t, ok)

	assert.Equal(t, int64(20001), rec.lastTTL(t), "the refresh's TTL, in ms")

	left = raw.PTTL(t.Context(), "expiry:long").Val()

	assert.LessOrEqual(t, left, 20001*time.Millisecond)
	assert.Greater(t, left, 19*time.Second)
}

func TestOpenBuildsANamedClientAndPings(t *testing.T) {
	t.Parallel()

	srv := startServer(t, testcontainers.WithCmdArgs("--requirepass", "s3cret"))

	var logs syncBuffer

	// The Provider logs the password's load through the client's logger, which carries the name WithName gives it.
	rec := newRecorderWith(redisclient.ProviderParams{Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	cfg := srv.config("open")
	cfg.Client.Password = fileURI(t, "s3cret")
	s := redislock.New(redislock.Params{Config: cfg, Provider: rec.provider()})

	assert.Zero(t, rec.builds.Load(), "building the store builds no client")

	require.NoError(t, s.Open(t.Context()))

	assert.Equal(t, int32(1), rec.builds.Load())
	assert.Contains(t, logs.String(), "redis password loaded")
	assert.Contains(t, logs.String(), "client=lock", "the client is named lock")
	assert.Contains(t, rec.names(), "ping", "open proves Redis answers")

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
			pauseWrites(t, raw)

			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()

			done := make(chan error, 1)

			go func() { done <- call(ctx) }()

			select {
			case err := <-done:
				require.ErrorIs(t, err, redislock.ErrNoAnswer)

				if name == "acquire" {
					require.NotErrorIs(t, err, context.DeadlineExceeded, "lock would read it as a busy name")
				} else {
					require.ErrorIs(t, err, context.DeadlineExceeded, "as other stores' calls do")
				}
			case <-time.After(2 * time.Second):
				require.FailNow(t, "the call didn't return when its deadline passed")
			}
		})
	}
}

func TestOpenReturnsWhenACancelOnlyContextEnds(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	s := redislock.New(redislock.Params{
		Config: redislock.Config{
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
	a := app(t, "redis", redislock.Config{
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
	s := redislock.New(redislock.Params{
		Config: redislock.Config{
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

func TestEndedClassifiesACallEndingWithItsContext(t *testing.T) {
	t.Parallel()

	expired, cancelExpired := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	t.Cleanup(cancelExpired)

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	reply := replyError("OOM command not allowed when used memory > 'maxmemory'")
	ioTimeout := &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}
	dialing := fmt.Errorf("dialing 10.0.0.5:6379: %w", context.DeadlineExceeded)
	refused := errors.New("connection refused")

	t.Run("an acquire's deadline never matches the deadline", func(t *testing.T) {
		t.Parallel()

		for _, err := range []error{nil, context.DeadlineExceeded, ioTimeout, dialing} {
			got := redislock.Ended(expired, err, true)

			require.ErrorIs(t, got, redislock.ErrNoAnswer)
			require.NotErrorIs(t, got, context.DeadlineExceeded, "lock would read it as a busy name")
		}
	})

	t.Run("a refresh's or release's deadline matches the deadline too", func(t *testing.T) {
		t.Parallel()

		for _, err := range []error{nil, context.DeadlineExceeded, ioTimeout, dialing} {
			got := redislock.Ended(expired, err, false)

			require.ErrorIs(t, got, redislock.ErrNoAnswer)
			require.ErrorIs(t, got, context.DeadlineExceeded)
		}
	})

	t.Run("only the deadline itself is dropped", func(t *testing.T) {
		t.Parallel()

		for _, hide := range []bool{true, false} {
			assert.Contains(t, redislock.Ended(expired, dialing, hide).Error(), "dialing 10.0.0.5:6379")
			assert.Contains(t, redislock.Ended(expired, ioTimeout, hide).Error(), "i/o timeout")
			require.ErrorIs(t, redislock.Ended(expired, ioTimeout, hide), os.ErrDeadlineExceeded)
		}

		assert.Equal(t, redislock.ErrNoAnswer, redislock.Ended(expired, context.DeadlineExceeded, true))
	})

	t.Run("a reply Redis sent comes back unchanged", func(t *testing.T) {
		t.Parallel()

		for _, ctx := range []context.Context{expired, cancelled} {
			for _, hide := range []bool{true, false} {
				require.Equal(t, error(reply), redislock.Ended(ctx, reply, hide))
			}
		}
	})

	t.Run("another error at the deadline comes back unchanged", func(t *testing.T) {
		t.Parallel()

		for _, hide := range []bool{true, false} {
			require.Equal(t, refused, redislock.Ended(expired, refused, hide))
		}
	})

	t.Run("a cancellation matches the context", func(t *testing.T) {
		t.Parallel()

		for _, hide := range []bool{true, false} {
			require.Equal(t, context.Canceled, redislock.Ended(cancelled, nil, hide))
			require.Equal(t, context.Canceled, redislock.Ended(cancelled, context.Canceled, hide))

			got := redislock.Ended(cancelled, refused, hide)

			require.ErrorIs(t, got, context.Canceled)
			require.ErrorIs(t, got, refused)
		}
	})
}

func TestPingEndedMatchesTheContextOnce(t *testing.T) {
	t.Parallel()

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	assert.Equal(t, "context canceled", redislock.PingEnded(cancelled, context.Canceled).Error())

	expired, cancelExpired := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelExpired()

	got := redislock.PingEnded(expired, &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded})

	require.ErrorIs(t, got, context.DeadlineExceeded, "a start that ran out of time reads as one")
	require.ErrorIs(t, got, os.ErrDeadlineExceeded)
}

func TestANeverOpenedStoreFailsItsCallsAndClosesQuietly(t *testing.T) {
	t.Parallel()

	s := redislock.New(
		redislock.Params{Config: redislock.Config{KeyPrefix: "billing"}, Provider: newRecorder().provider()},
	)

	for name, call := range storeCalls(s) {
		require.NotPanics(t, func() { require.Error(t, call(t.Context()), name) }, name)
	}

	require.NotPanics(t, func() { require.NoError(t, s.Close(t.Context())) })
}
