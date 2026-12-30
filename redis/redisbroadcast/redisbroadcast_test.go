package redisbroadcast_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/redis/redisbroadcast"
	"go.saifmahmud.name/pkg/redis/redisclient"
)

func TestTwoAppsOnOneRedis(t *testing.T) {
	t.Parallel()

	srv := startServer(t)

	var a, b collector

	var builds atomic.Int32

	ra := start(t, "redis", srv.config("orders"), &builds, a.subscribe())

	start(t, "redis", srv.config("orders"), &builds, b.subscribe())

	require.NoError(t, ra.Sender.Broadcast(t.Context(), "cache.evict", "k"))
	assert.Equal(t, []string{"k"}, b.waitFor(t, 1))
	assert.Equal(t, []string{"k"}, a.waitFor(t, 1), "the sender's own subscriber ran, its echo dropped")
	assert.Equal(t, int32(4), builds.Load(), "each half of each app built its own client")
}

func TestPublishThroughOneClusterNodeReachesAnother(t *testing.T) {
	t.Parallel()

	nodes := startCluster(t)

	var a, b collector

	var builds atomic.Int32

	// Each app's client targets one node alone, so the publisher's PUBLISH goes to node 1 and the subscriber's
	// SUBSCRIBE to node 2: the cluster carries the message between them.
	ra := start(t, "redis", nodes[0].config("orders"), &builds, a.subscribe())

	start(t, "redis", nodes[1].config("orders"), &builds, b.subscribe())

	for _, v := range []string{"k1", "k2", "k3"} {
		require.NoError(t, ra.Sender.Broadcast(t.Context(), "cache.evict", v))
	}

	assert.Equal(t, []string{"k1", "k2", "k3"}, b.waitFor(t, 3))
}

func TestClientsInClusterMode(t *testing.T) {
	t.Parallel()

	srv := startOneNodeCluster(t)

	cfg := srv.config("orders")
	cfg.Client.Topology.Cluster = true

	var a, b collector

	var builds atomic.Int32

	ra := start(t, "redis", cfg, &builds, a.subscribe())

	start(t, "redis", cfg, &builds, b.subscribe())

	require.NoError(t, ra.Sender.Broadcast(t.Context(), "cache.evict", "k"))
	assert.Equal(t, []string{"k"}, b.waitFor(t, 1))
	assert.Equal(t, []string{"k"}, a.waitFor(t, 1), "the sender's own subscriber ran, its echo dropped")
}

func TestPrefixesDontCross(t *testing.T) {
	t.Parallel()

	srv := startServer(t)

	var orders, billing collector

	var builds atomic.Int32

	ro := start(t, "redis", srv.config("orders"), &builds, orders.subscribe())
	rb := start(t, "redis", srv.config("billing"), &builds, billing.subscribe())

	require.NoError(t, ro.Sender.Broadcast(t.Context(), "cache.evict", "orders 1"))
	require.NoError(t, rb.Sender.Broadcast(t.Context(), "cache.evict", "billing 1"))
	require.NoError(t, ro.Sender.Broadcast(t.Context(), "cache.evict", "orders 2"))
	require.NoError(t, rb.Sender.Broadcast(t.Context(), "cache.evict", "billing 2"))

	// Each service's own two messages arrive, in order, through its own channel; anything crossing would be among them.
	assert.Equal(t, []string{"orders 1", "orders 2"}, orders.waitFor(t, 2))
	assert.Equal(t, []string{"billing 1", "billing 2"}, billing.waitFor(t, 2))
	assert.Equal(t, []string{"orders 1", "orders 2"}, orders.values())
}

func TestOnlySubscribedTopicsReachTheConnection(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	backend := redisbroadcast.New(redisbroadcast.Params{
		Config:   srv.config("orders"),
		Provider: redisclient.NewProvider(redisclient.ProviderParams{}),
	})

	sub, err := backend.OpenSubscriber(t.Context(), []string{"a"})
	require.NoError(t, err)

	t.Cleanup(func() { _ = sub.Close(context.WithoutCancel(t.Context())) })

	var (
		mu     sync.Mutex
		frames []string
	)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() {
		done <- sub.Serve(ctx, func(_ context.Context, f []byte) {
			mu.Lock()
			defer mu.Unlock()

			frames = append(frames, string(f))
		})
	}()

	raw := srv.raw(t)

	// The subscription is confirmed once OpenSubscriber returns, so a's subscriber count is already 1.
	assert.Equal(t, int64(0), raw.Publish(t.Context(), "orders:b", "b").Val(), "nobody receives b")
	assert.Equal(t, int64(1), raw.Publish(t.Context(), "orders:a", "a").Val())
	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()

		return len(frames) == 1
	}, 10*time.Second, time.Millisecond)

	cancel()
	require.NoError(t, <-done)

	mu.Lock()
	defer mu.Unlock()

	assert.Equal(t, []string{"a"}, frames)
}

func TestPublishReturnsWhenItsContextEnds(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	backend := redisbroadcast.New(redisbroadcast.Params{
		Config:   srv.config("orders"),
		Provider: redisclient.NewProvider(redisclient.ProviderParams{}),
	})

	pub, err := backend.OpenPublisher(t.Context())
	require.NoError(t, err)

	t.Cleanup(func() { _ = pub.Close(context.WithoutCancel(t.Context())) })

	// Redis holds every write, PUBLISH included, for longer than the test waits on any publish. A WRITE pause spares the
	// connection handshake, which isn't a write, so a publish dialling under it still stalls on PUBLISH itself, and it
	// spares CLIENT UNPAUSE, so the cleanup lifts it at once; an ALL pause holds both, the issuer's own commands too.
	const pause = 5 * time.Second

	raw := srv.raw(t)

	require.NoError(t, raw.Do(t.Context(), "CLIENT", "PAUSE", pause.Milliseconds(), "WRITE").Err())

	t.Cleanup(func() { _ = raw.Do(context.WithoutCancel(t.Context()), "CLIENT", "UNPAUSE").Err() })

	// within publishes with ctx and returns its error, failing the test unless it returns within a second of ctx
	// ending, well before the pause does.
	within := func(t *testing.T, ctx context.Context) error {
		t.Helper()

		done := make(chan error, 1)

		go func() { done <- pub.Publish(ctx, "cache.evict", []byte("k")) }()

		<-ctx.Done()

		select {
		case publishErr := <-done:
			return publishErr
		case <-time.After(time.Second):
			require.FailNow(t, "the publish didn't return when its context ended")

			return nil
		}
	}

	t.Run("deadline", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()

		require.ErrorIs(t, within(t, ctx), context.DeadlineExceeded)
	})

	t.Run("cancellation", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())

		time.AfterFunc(200*time.Millisecond, cancel)

		require.ErrorIs(t, within(t, ctx), context.Canceled)
	})
}

func TestABroadcastWhoseReplyIsLostIsPublishedOnce(t *testing.T) {
	t.Parallel()

	for name, cluster := range map[string]bool{"a single node": false, "a cluster": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var srv server

			if cluster {
				srv = startOneNodeCluster(t)
			} else {
				srv = startServer(t)
			}

			port := srv.losingReply(t, `"lost"`)

			if cluster {
				// A cluster-mode client dials the addresses the cluster announces.
				srv.cli(t, "CONFIG", "SET", "cluster-announce-port", port)
			}

			cfg := srv.config("orders")
			cfg.Client.Topology.Cluster = cluster
			cfg.Client.Topology.Addrs = []string{"127.0.0.1:" + port}

			var a, b collector

			var builds atomic.Int32

			sender := start(t, "redis", cfg, &builds, a.subscribe()).Sender

			start(t, "redis", srv.config("orders"), &builds, b.subscribe())

			require.Error(t, sender.Broadcast(t.Context(), "cache.evict", "lost"), "nothing says Redis took it")
			require.NoError(t, sender.Broadcast(t.Context(), "cache.evict", "next"))
			assert.Equal(t, []string{"lost", "next"}, b.waitFor(t, 2), "the other replica gets each message once")
		})
	}
}

func TestClosingTheSubscriptionUnsubscribes(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	backend := redisbroadcast.New(redisbroadcast.Params{
		Config:   srv.config("orders"),
		Provider: redisclient.NewProvider(redisclient.ProviderParams{}),
	})

	sub, err := backend.OpenSubscriber(t.Context(), []string{"a"})
	require.NoError(t, err)

	raw := srv.raw(t)
	subscribers := func() int64 { return raw.PubSubNumSub(t.Context(), "orders:a").Val()["orders:a"] }

	require.Equal(t, int64(1), subscribers(), "subscribed once OpenSubscriber returns")
	require.NoError(t, sub.Close(t.Context()))
	require.Eventually(t, func() bool { return subscribers() == 0 }, 10*time.Second, 10*time.Millisecond,
		"the channel loses its subscriber within ten seconds of Close returning")
}

func TestReconnectsWithoutReplaying(t *testing.T) {
	t.Parallel()

	srv := startServer(t)

	var got collector

	var builds atomic.Int32

	start(t, "redis", srv.config("orders"), &builds, got.subscribe())

	raw := srv.raw(t)
	frame := func(v string) string {
		return encodedFrame(t, "cache.evict", v)
	}

	// Kill the subscription's connection and publish before go-redis resubscribes: PUBLISH reports how many clients
	// received the message, so a 0 proves it was published in between.
	var between bool

	for range 50 {
		require.NoError(t, raw.Do(t.Context(), "CLIENT", "KILL", "TYPE", "pubsub").Err())

		if raw.Publish(t.Context(), "orders:cache.evict", frame("between")).Val() == 0 {
			between = true

			break
		}
	}

	require.True(t, between, "never published while the subscription was down")
	require.Eventually(t, func() bool {
		return raw.PubSubNumSub(t.Context(), "orders:cache.evict").Val()["orders:cache.evict"] == 1
	}, 10*time.Second, 10*time.Millisecond, "the subscription comes back")
	require.Equal(t, int64(1), raw.Publish(t.Context(), "orders:cache.evict", frame("after")).Val())
	assert.Equal(t, []string{"after"}, got.waitFor(t, 1), "the message in between is never replayed")
}

func TestUnselectedBackendBuildsNoClient(t *testing.T) {
	t.Parallel()

	var (
		builds atomic.Int32
		got    collector
	)

	r := start(t, "local", redisbroadcast.Config{}, &builds, broadcast.ProvideLocal(), got.subscribe())

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "k"))
	assert.Equal(t, []string{"k"}, got.waitFor(t, 1))
	assert.Zero(t, builds.Load())
}

func TestInvalidPrefixFailsStartup(t *testing.T) {
	t.Parallel()

	for name, prefix := range map[string]string{"empty": "", "colon": "orders:eu"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var builds atomic.Int32

			app := fx.New(
				fx.NopLogger,
				broadcast.Module,
				fx.Supply(broadcast.Config{Mode: "redis"}, redisbroadcast.Config{
					ChannelPrefix: prefix,
					Client: redisclient.Config{
						Topology: redisclient.Topology{Addrs: []string{"127.0.0.1:6379"}},
					},
				}, counting(&builds)),
				redisbroadcast.Module,
				fx.Invoke(func(broadcast.Sender) {}),
			)

			require.NoError(t, app.Err())

			err := app.Start(t.Context())

			require.Error(t, err)
			assert.Contains(t, err.Error(), "redis.channel_prefix")

			if prefix != "" {
				require.ErrorIs(t, err, redisbroadcast.ErrInvalidChannelPrefix)
			}

			assert.Zero(t, builds.Load(), "no client is built for an invalid section")
		})
	}
}

func TestClientProblemsAreReportedWithAMissingPrefix(t *testing.T) {
	t.Parallel()

	backend := redisbroadcast.New(
		redisbroadcast.Params{Provider: redisclient.NewProvider(redisclient.ProviderParams{})},
	)

	_, err := backend.OpenPublisher(t.Context())

	require.Error(t, err)
	assert.Contains(t, err.Error(), "redis.channel_prefix")
	assert.Contains(t, err.Error(), "redis.client.addrs")
}

func TestTheOnlyBackendIsSelectedWithModeUnset(t *testing.T) {
	t.Parallel()

	srv := startServer(t)

	var (
		a, b   collector
		builds atomic.Int32
	)

	ra := start(t, "", srv.config("orders"), &builds, a.subscribe())

	start(t, "redis", srv.config("orders"), &builds, b.subscribe())

	require.NoError(t, ra.Sender.Broadcast(t.Context(), "cache.evict", "k"))
	assert.Equal(t, []string{"k"}, b.waitFor(t, 1), "the broadcast travelled over Redis")
}

// errNoRedis is the failure a test's Provider returns in place of a client.
var errNoRedis = errors.New("no redis")

func TestClientRunsAtRedisclientDefaults(t *testing.T) {
	t.Parallel()

	var (
		mu    sync.Mutex
		specs []redisclient.Spec
	)

	backend := redisbroadcast.New(redisbroadcast.Params{
		Config: redisbroadcast.Config{
			ChannelPrefix: "orders",
			Client:        redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"127.0.0.1:1"}}},
		},
		Provider: func(spec redisclient.Spec, _ ...redisclient.Option) (goredis.UniversalClient, error) {
			mu.Lock()
			defer mu.Unlock()

			specs = append(specs, spec)

			return nil, errNoRedis
		},
	})

	_, err := backend.OpenPublisher(t.Context())
	require.ErrorIs(t, err, errNoRedis)

	_, err = backend.OpenSubscriber(t.Context(), []string{"cache.evict"})
	require.ErrorIs(t, err, errNoRedis)

	mu.Lock()
	defer mu.Unlock()

	require.Len(t, specs, 2)

	for _, spec := range specs {
		assert.Equal(t, []string{"127.0.0.1:1"}, spec.Config.Topology.Addrs)
		assert.Zero(t, spec.Settings, "the client runs at redisclient's default timeouts and connection lifetimes")
	}
}
