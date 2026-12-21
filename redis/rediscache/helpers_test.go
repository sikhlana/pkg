package rediscache_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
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

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/redis/rediscache"
	"go.saifmahmud.name/pkg/redis/redisclient"
)

// image is the Redis image the integration tests run, as redisclient's do.
const image = "redis:7.4-alpine"

// server is a Redis container and the address the test process reaches it on.
type server struct {
	ctr  *tcredis.RedisContainer
	host string
	port int
}

// addr returns the address the test process reaches s on.
func (s server) addr() string {
	return net.JoinHostPort(s.host, strconv.Itoa(s.port))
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

	return server{ctr: ctr, host: host, port: int(port.Num())}
}

// clusterNodes is how many nodes startCluster starts.
const clusterNodes = 3

// startCluster starts a Redis cluster of clusterNodes nodes on its own Docker network, skipping under -short, and
// returns its nodes. The nodes find each other by network alias, which redis-cli resolves when it creates the cluster,
// and gossip over their container addresses. Once the cluster is healthy, each node announces the host and mapped
// port the test process reaches it on as its client endpoint, so a cluster client's slot map and redirects resolve
// from outside Docker.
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

	for _, n := range nodes {
		n.cli(t, "CONFIG", "SET", "cluster-announce-hostname", n.host)
		n.cli(t, "CONFIG", "SET", "cluster-preferred-endpoint-type", "hostname")
		n.cli(t, "CONFIG", "SET", "cluster-announce-port", strconv.Itoa(n.port))
	}

	// Gossip carries each node's new endpoint to the others; until it has, a node's slot map can point a client at a
	// container address.
	for _, n := range nodes {
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			out, outErr := n.output(t.Context(), "CLUSTER", "SLOTS")

			if !assert.NoError(c, outErr) {
				return
			}

			for _, other := range nodes {
				assert.Contains(c, out, "\n"+strconv.Itoa(other.port)+"\n", "node %s announces its port", other.addr())
			}
		}, 30*time.Second, 50*time.Millisecond)
	}

	return nodes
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

		if assert.NoError(c, err) {
			assert.True(c, strings.HasPrefix(out, "cluster_state:ok"), out)
		}
	}, 30*time.Second, 50*time.Millisecond)
}

// config returns a store section for prefix on s.
func (s server) config(prefix string) rediscache.Config {
	return rediscache.Config{
		KeyPrefix: prefix,
		Client:    redisclient.Config{Topology: redisclient.Topology{Addrs: []string{s.addr()}}},
	}
}

// clusterConfig returns a store section for prefix on the cluster nodes make up, seeded with every node.
func clusterConfig(nodes []server, prefix string) rediscache.Config {
	addrs := make([]string, 0, len(nodes))

	for _, n := range nodes {
		addrs = append(addrs, n.addr())
	}

	return rediscache.Config{
		KeyPrefix: prefix,
		Client:    redisclient.Config{Topology: redisclient.Topology{Addrs: addrs}},
	}
}

// raw returns a plain go-redis client on s, closed when the test ends.
func (s server) raw(t *testing.T) *goredis.Client {
	t.Helper()

	c := goredis.NewClient(&goredis.Options{Addr: s.addr()})

	t.Cleanup(func() { _ = c.Close() })

	return c
}

// recorder is a redisclient.Provider that keeps the clients it builds, counts them, and records every command they
// send.
type recorder struct {
	next redisclient.Provider

	builds atomic.Int32

	mu       sync.Mutex
	specs    []redisclient.Spec
	clients  []goredis.UniversalClient
	commands [][]any
}

// newRecorder returns a recorder over redisclient's own Provider.
func newRecorder() *recorder {
	return newRecorderWith(redisclient.ProviderParams{})
}

// newRecorderWith returns a recorder over redisclient's own Provider, built from p.
func newRecorderWith(p redisclient.ProviderParams) *recorder {
	return &recorder{next: redisclient.NewProvider(p)}
}

// provider returns the recorder as a redisclient.Provider.
func (r *recorder) provider() redisclient.Provider {
	return func(spec redisclient.Spec, opts ...redisclient.Option) (goredis.UniversalClient, error) {
		r.builds.Add(1)

		r.mu.Lock()
		r.specs = append(r.specs, spec)
		r.mu.Unlock()

		c, err := r.next(spec, opts...)
		if err != nil {
			return nil, err
		}

		c.AddHook(hook{r: r})

		r.mu.Lock()
		defer r.mu.Unlock()

		r.clients = append(r.clients, c)

		return c, nil
	}
}

// client returns the only client the recorder built.
func (r *recorder) client(t *testing.T) goredis.UniversalClient {
	t.Helper()

	r.mu.Lock()
	defer r.mu.Unlock()

	require.Len(t, r.clients, 1)

	return r.clients[0]
}

// last returns the arguments of the last command named name sent so far, lowercased name, failing the test when none
// was.
func (r *recorder) last(t *testing.T, name string) []any {
	t.Helper()

	r.mu.Lock()
	defer r.mu.Unlock()

	for _, v := range slices.Backward(r.commands) {
		if strings.EqualFold(fmt.Sprint(v[0]), name) {
			return v
		}
	}

	require.FailNow(t, "no command sent", name)

	return nil
}

// names returns the name of every command sent so far, lowercased.
func (r *recorder) names() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]string, 0, len(r.commands))

	for _, args := range r.commands {
		out = append(out, strings.ToLower(fmt.Sprint(args[0])))
	}

	return out
}

// hook records the commands a recorder's client sends.
type hook struct {
	r *recorder
}

// DialHook dials as go-redis would.
func (hook) DialHook(next goredis.DialHook) goredis.DialHook {
	return next
}

// ProcessHook records the command, then sends it.
func (h hook) ProcessHook(next goredis.ProcessHook) goredis.ProcessHook {
	return func(ctx context.Context, cmd goredis.Cmder) error {
		h.r.mu.Lock()
		h.r.commands = append(h.r.commands, cmd.Args())
		h.r.mu.Unlock()

		return next(ctx, cmd)
	}
}

// ProcessPipelineHook sends the pipeline as go-redis would.
func (hook) ProcessPipelineHook(next goredis.ProcessPipelineHook) goredis.ProcessPipelineHook {
	return next
}

// newStore returns the store rediscache.New builds from p, failing the test when it fails.
func newStore(t *testing.T, p rediscache.Params) *rediscache.Store {
	t.Helper()

	s, err := rediscache.New(p)
	require.NoError(t, err)

	return s
}

// open opens a store with cfg through rec, on the test's context, and closes it when the test ends.
func open(t *testing.T, cfg rediscache.Config, rec *recorder) *rediscache.Store {
	t.Helper()

	s := newStore(t, rediscache.Params{Name: instance, Config: cfg, Provider: rec.provider()})
	require.NoError(t, s.Open(t.Context()))

	t.Cleanup(func() { _ = s.Close(context.WithoutCancel(t.Context())) })

	return s
}

// instance is the name the test apps declare their redis instance under.
const instance = "app"

// sections is the test apps' store sections: the redis section alone.
type sections struct {
	Redis rediscache.Config `mapstructure:"redis" validate:"-"`
}

// entries gives cache each instance's entry in cfgs, by instance name.
func entries(cfgs map[string]cache.InstanceConfig[sections]) fx.Option {
	return cache.ProvideConfig(func() cache.Config[sections] { return cfgs })
}

// redisEntry returns an instance's entry holding cfg as its redis section and store as its store.
func redisEntry(store string, cfg rediscache.Config) cache.InstanceConfig[sections] {
	return cache.InstanceConfig[sections]{Store: store, Stores: sections{Redis: cfg}}
}

// onRedis returns the entries of the one instance named instance, leaving its store to resolve to redis, with cfg as
// its redis section.
func onRedis(cfg rediscache.Config) map[string]cache.InstanceConfig[sections] {
	return map[string]cache.InstanceConfig[sections]{instance: redisEntry("", cfg)}
}

// declared declares each instance cfgs holds an entry for and gives cache the entries.
func declared(cfgs map[string]cache.InstanceConfig[sections]) fx.Option {
	opts := []fx.Option{entries(cfgs)}

	for name := range cfgs {
		opts = append(opts, cache.ProvideInstance(name))
	}

	return fx.Options(opts...)
}

// app is a test app with rediscache, the instance named instance, the default, on redis with cfg as its section,
// rec's Provider, and opts.
func app(t *testing.T, cfg rediscache.Config, rec *recorder, opts ...fx.Option) *fx.App {
	t.Helper()

	return fx.New(
		fx.NopLogger,
		cache.Module,
		rediscache.Module,
		fx.Supply(rec.provider()),
		declared(onRedis(cfg)),
		fx.Options(opts...),
		fx.Invoke(func(*cache.Cache) {}),
	)
}

// started builds and starts an app with rediscache, whose default cache is the instance def names, with an instance
// declared for each entry of cfgs, rec's Provider and opts, populating the Cache, and stops it when the test ends.
func started(
	t *testing.T,
	def string,
	cfgs map[string]cache.InstanceConfig[sections],
	rec *recorder,
	opts ...fx.Option,
) *cache.Cache {
	t.Helper()

	var c *cache.Cache

	a := fxtest.New(t,
		fx.NopLogger,
		cache.Module,
		rediscache.Module,
		fx.Supply(rec.provider()),
		cache.WithSettings(cache.Settings{Default: def}),
		declared(cfgs),
		fx.Options(opts...),
		fx.Populate(&c),
	)

	a.RequireStart()
	t.Cleanup(a.RequireStop)

	return c
}

// silent returns an address that accepts connections and never answers, closed when the test ends.
func silent(t *testing.T) string {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	t.Cleanup(func() { _ = ln.Close() })

	return ln.Addr().String()
}

// fileURI writes contents to a file in a temporary directory and returns a configvalue String reading it.
func fileURI(t *testing.T, contents string) configvalue.String {
	t.Helper()

	path := filepath.Join(t.TempDir(), "value")

	require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))

	var v configvalue.String

	require.NoError(t, v.UnmarshalText([]byte("file://"+path)))

	return v
}

// missingFile returns a configvalue String reading a file that doesn't exist.
func missingFile(t *testing.T) configvalue.String {
	t.Helper()

	var v configvalue.String

	require.NoError(t, v.UnmarshalText([]byte("file://"+filepath.Join(t.TempDir(), "missing"))))

	return v
}

// syncBuffer is a bytes.Buffer safe for concurrent use, for a log handler written from the client's goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends p.
func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

// String returns what was written so far.
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// pauseWrites makes Redis hold every write, the cache's scripts included, for longer than a test waits on any call,
// and lifts the pause when the test ends. A WRITE pause spares CLIENT UNPAUSE and PING, so the lift is immediate and a
// store still opens. A single node has no socket timeout by default, so a call held this way returns only through its
// context.
func pauseWrites(t *testing.T, raw *goredis.Client) {
	t.Helper()

	const pause = 5 * time.Second

	require.NoError(t, raw.Do(t.Context(), "CLIENT", "PAUSE", pause.Milliseconds(), "WRITE").Err())

	t.Cleanup(func() { _ = raw.Do(context.WithoutCancel(t.Context()), "CLIENT", "UNPAUSE").Err() })
}

// storeCalls returns one call of each of s's operations Redis's write pause holds on the key count, by operation.
func storeCalls(s cache.ManyStore) map[string]func(ctx context.Context) error {
	return map[string]func(ctx context.Context) error{
		"get": func(ctx context.Context) error {
			_, _, err := s.Get(ctx, "count")

			return err
		},
		"put": func(ctx context.Context) error {
			return s.Put(ctx, "count", []byte("1"), time.Minute)
		},
		"compare-and-swap": func(ctx context.Context) error {
			_, err := s.CompareAndSwap(ctx, "count", nil, []byte("1"), time.Minute)

			return err
		},
		"increment": func(ctx context.Context) error {
			_, _, err := s.Increment(ctx, "count", 1)

			return err
		},
		"forget": func(ctx context.Context) error {
			return s.Forget(ctx, "count")
		},
		"flush": func(ctx context.Context) error {
			return s.Flush(ctx)
		},
		"get many": func(ctx context.Context) error {
			_, err := s.GetMany(ctx, []string{"count"})

			return err
		},
		"put many": func(ctx context.Context) error {
			return s.PutMany(ctx, map[string][]byte{"count": []byte("1")}, time.Minute)
		},
	}
}

// shardOf returns the index, in CLUSTER SHARDS' order, of the shard whose slot ranges hold key's slot.
func shardOf(t *testing.T, raw *goredis.Client, key string) int {
	t.Helper()

	shards, err := raw.ClusterShards(t.Context()).Result()
	require.NoError(t, err)

	slot, err := raw.ClusterKeySlot(t.Context(), key).Result()
	require.NoError(t, err)

	for i, shard := range shards {
		for _, r := range shard.Slots {
			if r.Start <= slot && slot <= r.End {
				return i
			}
		}
	}

	require.FailNow(t, "no shard holds the key's slot", "%s: slot %d", key, slot)

	return -1
}
