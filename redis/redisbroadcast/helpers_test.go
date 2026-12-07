package redisbroadcast_test

import (
	"context"
	"net"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/redis/redisbroadcast"
	"go.saifmahmud.name/pkg/redis/redisclient"
)

// image is the Redis image the integration tests run, as redisclient's do.
const image = "redis:7.4-alpine"

// server is a Redis container.
type server struct {
	ctr  *tcredis.RedisContainer
	addr string
}

// startServer starts a Redis container, skipping under -short, and terminates it at the end of the test.
func startServer(t *testing.T) server {
	t.Helper()

	if testing.Short() {
		t.Skip("starts a Redis container")
	}

	ctr, err := tcredis.Run(t.Context(), image)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	host, err := ctr.Host(t.Context())
	require.NoError(t, err)

	port, err := ctr.MappedPort(t.Context(), "6379/tcp")
	require.NoError(t, err)

	return server{ctr: ctr, addr: net.JoinHostPort(host, strconv.Itoa(int(port.Num())))}
}

// config returns a connector section for prefix on s.
func (s server) config(prefix string) redisbroadcast.Config {
	return redisbroadcast.Config{
		ChannelPrefix: prefix,
		Client:        redisclient.Config{Topology: redisclient.Topology{Addrs: []string{s.addr}}},
	}
}

// raw returns a plain go-redis client on s, closed when the test ends.
func (s server) raw(t *testing.T) *goredis.Client {
	t.Helper()

	c := goredis.NewClient(&goredis.Options{Addr: s.addr})

	t.Cleanup(func() { _ = c.Close() })

	return c
}

// counting returns a redisclient.Provider that counts the clients it builds.
func counting(builds *atomic.Int32) redisclient.Provider {
	next := redisclient.NewProvider(redisclient.ProviderParams{})

	return func(cfg redisclient.Config, opts ...redisclient.Option) (goredis.UniversalClient, error) {
		builds.Add(1)

		return next(cfg, opts...)
	}
}

// runnersParams collects a test app's kernelrun runners.
type runnersParams struct {
	fx.In

	Runners []kernelrun.Runner `group:"kernelrun:runner"`
}

// replica is a started test app.
type replica struct {
	Sender   broadcast.Sender
	Receiver *broadcast.Receiver
}

// start builds and starts an app with broadcast in mode, its runner, redisbroadcast with cfg and a Provider counting
// into builds, runs it, waits for it to serve, and stops it all when the test ends.
func start(t *testing.T, mode string, cfg redisbroadcast.Config, builds *atomic.Int32, opts ...fx.Option) replica {
	t.Helper()

	var (
		r       replica
		runners []kernelrun.Runner
	)

	app := fxtest.New(t,
		fx.NopLogger,
		broadcast.Module,
		broadcast.ProvideRunner(),
		fx.Supply(broadcast.Config{Mode: mode}, cfg, counting(builds)),
		redisbroadcast.Module,
		fx.Options(opts...),
		fx.Populate(&r.Sender, &r.Receiver),
		fx.Invoke(func(p runnersParams) { runners = p.Runners }),
	)

	app.RequireStart()

	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))

	var wg sync.WaitGroup

	for _, rn := range runners {
		wg.Go(func() { _ = rn.Func(ctx) })
	}

	t.Cleanup(func() {
		cancel()
		wg.Wait()
		app.RequireStop()
	})

	check := r.Receiver.Check()

	require.Eventually(t, func() bool { return check(t.Context()) == nil }, 10*time.Second, time.Millisecond)

	return r
}

// collector records what a subscriber was called with.
type collector struct {
	mu  sync.Mutex
	got []string
}

// subscribe registers c as a subscriber of cache.evict.
func (c *collector) subscribe() fx.Option {
	return broadcast.ProvideSubscriber[string]("cache.evict", func() func(context.Context, string) error {
		return func(_ context.Context, v string) error {
			c.mu.Lock()
			defer c.mu.Unlock()

			c.got = append(c.got, v)

			return nil
		}
	})
}

// values returns what the subscriber was called with so far.
func (c *collector) values() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.got)
}

// waitFor waits until the collector holds n values and returns them.
func (c *collector) waitFor(t *testing.T, n int) []string {
	t.Helper()

	require.Eventually(t, func() bool { return len(c.values()) >= n }, 10*time.Second, time.Millisecond)

	return c.values()
}
