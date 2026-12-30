package redisbroadcast_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
	"github.com/testcontainers/testcontainers-go/network"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/redis/redisbroadcast"
	"go.saifmahmud.name/pkg/redis/redisclient"
)

// image is the Redis image the integration tests run, as redisclient's do.
const image = "redis:7.4-alpine"

// server is a Redis container and the address the test process reaches it on.
type server struct {
	ctr  *tcredis.RedisContainer
	addr string
	port int
}

// startServer starts a Redis container with opts, skipping under -short, and terminates it at the end of the test.
func startServer(t *testing.T, opts ...testcontainers.ContainerCustomizer) server {
	t.Helper()

	if testing.Short() {
		t.Skip("starts a Redis container")
	}

	ctr, err := tcredis.Run(t.Context(), image, opts...)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	host, err := ctr.Host(t.Context())
	require.NoError(t, err)

	port, err := ctr.MappedPort(t.Context(), "6379/tcp")
	require.NoError(t, err)

	return server{ctr: ctr, addr: net.JoinHostPort(host, strconv.Itoa(int(port.Num()))), port: int(port.Num())}
}

// clusterNodes is how many nodes startCluster starts.
const clusterNodes = 3

// startCluster starts a Redis cluster of clusterNodes nodes on its own Docker network, skipping under -short, and
// returns its nodes, each reached through its own mapped port. The nodes find each other by network alias, which
// redis-cli resolves when it creates the cluster.
func startCluster(t *testing.T) []server {
	t.Helper()

	if testing.Short() {
		t.Skip("starts a Redis cluster")
	}

	nw, err := network.New(t.Context())
	testcontainers.CleanupNetwork(t, nw)
	require.NoError(t, err)

	nodes := make([]server, clusterNodes)
	create := []string{"--cluster", "create"}

	for i := range nodes {
		alias := "node" + strconv.Itoa(i+1)
		nodes[i] = startServer(t,
			network.WithNetwork([]string{alias}, nw),
			testcontainers.WithCmdArgs("--cluster-enabled", "yes"),
		)
		create = append(create, alias+":6379")
	}

	nodes[0].cli(t, append(create, "--cluster-replicas", "0", "--cluster-yes")...)

	for _, n := range nodes {
		n.waitClusterOK(t)
	}

	return nodes
}

// startOneNodeCluster starts a cluster-enabled Redis owning every slot, skipping under -short, announcing the address
// the test process reaches it on so a cluster-mode client's redirects resolve, as redisclient's
// TestRedisClusterBehindOneEndpoint builds one.
func startOneNodeCluster(t *testing.T) server {
	t.Helper()

	srv := startServer(t, testcontainers.WithCmdArgs("--cluster-enabled", "yes"))

	srv.cli(t, "CLUSTER", "ADDSLOTSRANGE", "0", "16383")
	srv.cli(t, "CONFIG", "SET", "cluster-announce-ip", "127.0.0.1")
	srv.cli(t, "CONFIG", "SET", "cluster-announce-port", strconv.Itoa(srv.port))
	srv.waitClusterOK(t)

	return srv
}

// output runs redis-cli with args in the container and returns its output, stdout and stderr merged without Docker's
// stream headers, and an error on a non-zero exit. It never fails the test, so a condition retried by
// require.EventuallyWithT can use it off the test's goroutine.
func (s server) output(ctx context.Context, args ...string) (string, error) {
	code, out, err := s.ctr.Exec(ctx, append([]string{"redis-cli"}, args...), tcexec.Multiplexed())
	if err != nil {
		return "", err
	}

	text, err := io.ReadAll(out)
	if err != nil {
		return "", err
	}

	if code != 0 {
		return string(text), fmt.Errorf("redis-cli %v exited %d: %s", args, code, text)
	}

	return string(text), nil
}

// cli runs redis-cli with args in the container and returns its output, failing the test on a non-zero exit.
func (s server) cli(t *testing.T, args ...string) string {
	t.Helper()

	out, err := s.output(t.Context(), args...)
	require.NoError(t, err)

	return out
}

// waitClusterOK waits until s reports its cluster healthy, retrying a CLUSTER INFO that fails meanwhile.
func (s server) waitClusterOK(t *testing.T) {
	t.Helper()

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		out, err := s.output(t.Context(), "CLUSTER", "INFO")
		// CLUSTER INFO's first line is the state, so a prefix check also proves output carries no stream headers.
		if assert.NoError(c, err) {
			assert.True(c, strings.HasPrefix(out, "cluster_state:ok"), out)
		}
	}, 30*time.Second, 50*time.Millisecond)
}

// config returns a backend section for prefix on s.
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

// losingReply forwards connections on the port it returns to s until the test ends, and loses the reply to the first
// command holding text: Redis runs the command, and the client's connection closes in place of the reply, as when a
// network or a failing-over Redis drops it.
func (s server) losingReply(t *testing.T, text string) string {
	t.Helper()

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	t.Cleanup(func() { _ = l.Close() })

	var lost atomic.Bool

	go func() {
		for {
			conn, acceptErr := l.Accept()
			if acceptErr != nil {
				return
			}

			client := &lossyConn{Conn: conn, text: text, lost: &lost}

			redis, dialErr := net.Dial("tcp", s.addr)
			if dialErr != nil {
				_ = client.Close()

				continue
			}

			go func() {
				_, _ = io.Copy(redis, client)
				_ = redis.Close()
			}()

			go func() {
				_, _ = io.Copy(client, redis)
				_ = client.Close()
			}()
		}
	}()

	_, port, err := net.SplitHostPort(l.Addr().String())
	require.NoError(t, err)

	return port
}

// lossyConn is a client's connection to losingReply's port. Once it has read the first command holding text on any of
// them, as lost records, it fails the write of the reply.
type lossyConn struct {
	net.Conn

	text   string
	lost   *atomic.Bool
	losing atomic.Bool
}

// Read reads what the client sent, noting the command whose reply is to be lost.
func (c *lossyConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)

	if strings.Contains(string(b[:n]), c.text) && c.lost.CompareAndSwap(false, true) {
		c.losing.Store(true)
	}

	return n, err
}

// Write passes a reply on to the client, unless it's the one to lose.
func (c *lossyConn) Write(b []byte) (int, error) {
	if c.losing.Load() {
		return 0, net.ErrClosed
	}

	return c.Conn.Write(b)
}

// counting returns a redisclient.Provider that counts the clients it builds.
func counting(builds *atomic.Int32) redisclient.Provider {
	next := redisclient.NewProvider(redisclient.ProviderParams{})

	return func(spec redisclient.Spec, opts ...redisclient.Option) (goredis.UniversalClient, error) {
		builds.Add(1)

		return next(spec, opts...)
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
