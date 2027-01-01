package redisclient_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"maps"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"
	"github.com/redis/go-redis/v9/push"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/redis/redisclient"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// farSide is a dialer's backend whose far side is a network of its own: the addresses in hosts are the only ones there,
// under names that resolve nowhere else, each standing for a server of the test's. Its connections have no socket of
// their own, as one that shares a tunnel hasn't. It counts its dials by address, so a connection that doesn't go through
// it either fails or goes uncounted.
type farSide struct {
	hosts map[string]string

	mu    sync.Mutex
	dials map[string]int
}

func (*farSide) Open(context.Context) error { return nil }

func (*farSide) Close(context.Context) error { return nil }

func (f *farSide) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	f.mu.Lock()

	if f.dials == nil {
		f.dials = map[string]int{}
	}

	f.dials[addr]++
	server, known := f.hosts[addr]
	f.mu.Unlock()

	if !known {
		return nil, &net.DNSError{Err: "no such host on the far side", Name: addr, IsNotFound: true}
	}

	conn, err := (&net.Dialer{}).DialContext(ctx, network, server)
	if err != nil {
		return nil, err
	}

	return farConn{conn}, nil
}

// farConn is a connection to a server on the far side.
type farConn struct{ net.Conn }

// dialled returns how often each address was dialled.
func (f *farSide) dialled() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return maps.Clone(f.dials)
}

// through returns an app's dialers, one named private over b.
func through(t *testing.T, b dialer.Backend) *dialer.Dialers {
	t.Helper()

	dialers, err := dialer.New(dialer.Params{
		Lifecycle: fxtest.NewLifecycle(t),
		Backends:  map[string]dialer.Backend{"private": b},
	})
	require.NoError(t, err)

	return dialers
}

// privately returns a Config for addrs on the dialer named private.
func privately(addrs ...string) redisclient.Config {
	return redisclient.Config{Topology: redisclient.Topology{Addrs: addrs}, Dialer: "private"}
}

// addr returns the address the test process reaches the server on.
func (s server) addr() string {
	return s.config().Topology.Addrs[0]
}

func TestDialerThatIsntThereFailsTheBuildWithTheOtherProblems(t *testing.T) {
	t.Parallel()

	far := &farSide{}
	cfg := redisclient.Config{Dialer: "privat", Pool: redisclient.PoolConfig{MaxConns: -1}}

	_, err := redisclient.NewProvider(redisclient.ProviderParams{Dialers: through(t, far)})(
		redisclient.Spec{Config: cfg})

	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	require.ErrorContains(t, err, `dialer: unknown dialer: "privat"; defined: private`)
	assert.ElementsMatch(t, []string{"addrs", "pool.max_conns", "dialer"}, keys(t, err))

	cfg = privately("redis.invalid:6379")
	cfg.Dialer = "privat"
	cfg.Pool.MinIdleConns = 2

	_, err = redisclient.NewProvider(redisclient.ProviderParams{Dialers: through(t, far)})(
		redisclient.Spec{Config: cfg})

	assert.Equal(t, []string{"dialer"}, keys(t, err))
	assert.Empty(t, far.dialled())
}

func TestDialerNamedInAnAppWithNone(t *testing.T) {
	t.Parallel()

	_, err := redisclient.NewProvider(redisclient.ProviderParams{})(
		redisclient.Spec{Config: privately("redis.invalid:6379")})

	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	assert.ErrorContains(t, err, `dialer: unknown dialer: "private"`)
}

func TestClientWithNoDialerLeavesDiallingToGoRedis(t *testing.T) {
	t.Parallel()

	for name, topology := range map[string]redisclient.Topology{
		"single node": {Addrs: []string{"redis.invalid:6379"}},
		"cluster":     {Addrs: []string{"redis.invalid:6379"}, Cluster: true},
		"sentinel":    {Addrs: []string{"sentinel.invalid:26379"}, MasterName: "primary"},
	} {
		uo, err := redisclient.UniversalOptions(redisclient.Spec{Config: redisclient.Config{Topology: topology}})
		require.NoError(t, err, name)

		assert.Nil(t, uo.Dialer, name)
		assert.Nil(t, uo.MaintNotificationsConfig, name)
	}
}

func TestClientWithADialerNamesNoEndpointType(t *testing.T) {
	t.Parallel()

	d, err := through(t, &farSide{}).Dialer("private")
	require.NoError(t, err)

	uo, err := redisclient.UniversalOptionsThrough(redisclient.Spec{Config: privately("redis.invalid:6379")}, d)
	require.NoError(t, err)

	assert.NotNil(t, uo.Dialer)
	assert.Equal(t, maintnotifications.EndpointTypeNone, uo.MaintNotificationsConfig.EndpointType)
	assert.Empty(t, uo.MaintNotificationsConfig.Mode, "the notifications stay as go-redis has them by default")
}

// tlsListener accepts TLS connections on 127.0.0.1 with a certificate for names, and returns its address.
func tlsListener(t *testing.T, a authority, names ...string) string {
	t.Helper()

	_, certPath, keyPath := a.issue(t, t.TempDir(), names...)
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	require.NoError(t, err)

	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}

			go func() {
				defer conn.Close()

				_, _ = io.Copy(io.Discard, conn)
			}()
		}
	}()

	return ln.Addr().String()
}

func TestDialerVerifiesEachNodeUnderItsOwnName(t *testing.T) {
	t.Parallel()

	a := newAuthority(t)
	far := &farSide{hosts: map[string]string{
		"node1.invalid:6379": tlsListener(t, a, "node1.invalid"),
		"node2.invalid:6379": tlsListener(t, a, "node2.invalid"),
		"node3.invalid:6379": tlsListener(t, a, "node1.invalid"),
	}}

	d, err := through(t, far).Dialer("private")
	require.NoError(t, err)

	cfg := privately("node1.invalid:6379", "node2.invalid:6379")
	cfg.TLS = tlsconfig.ClientConfig{
		Enabled: true,
		CA:      fileURI[[]byte](writeFile(t, t.TempDir(), "ca.pem", string(a.pem))),
	}

	uo, err := redisclient.UniversalOptionsThrough(redisclient.Spec{Config: cfg}, d)
	require.NoError(t, err)

	for _, addr := range []string{"node1.invalid:6379", "node2.invalid:6379"} {
		conn, dialErr := uo.Dialer(t.Context(), "tcp", addr)
		require.NoError(t, dialErr, addr)
		assert.IsType(t, &tls.Conn{}, conn, addr)
		require.NoError(t, conn.Close())
	}

	conn, err := uo.Dialer(t.Context(), "tcp", "node3.invalid:6379")
	require.Error(t, err, "its certificate is another node's")
	assert.Nil(t, conn)

	hostErr, isHostErr := errors.AsType[x509.HostnameError](err)
	require.True(t, isHostErr, "%v", err)
	assert.Equal(t, "node3.invalid", hostErr.Host)

	cfg.TLS.ServerName = "node1.invalid"

	uo, err = redisclient.UniversalOptionsThrough(redisclient.Spec{Config: cfg}, d)
	require.NoError(t, err)

	conn, err = uo.Dialer(t.Context(), "tcp", "node3.invalid:6379")
	require.NoError(t, err, "server_name is the name every node is verified under")
	require.NoError(t, conn.Close())
}

// watched is a far side whose connections say when they're closed.
type watched struct {
	farSide

	closed atomic.Int32
}

func (w *watched) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	conn, err := w.farSide.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}

	return &watchedConn{Conn: conn, closed: &w.closed}, nil
}

type watchedConn struct {
	net.Conn

	closed *atomic.Int32
}

func (c *watchedConn) Close() error {
	c.closed.Add(1)

	return c.Conn.Close()
}

func TestDialerClosesAConnectionItCantVerify(t *testing.T) {
	t.Parallel()

	a := newAuthority(t)
	far := &watched{hosts: map[string]string{"redis.invalid:6379": tlsListener(t, a)}}

	d, err := through(t, far).Dialer("private")
	require.NoError(t, err)

	cfg := privately("redis.invalid:6379")
	cfg.TLS = tlsconfig.ClientConfig{
		Enabled: true,
		CA:      fileURI[[]byte](writeFile(t, t.TempDir(), "ca.pem", string(a.pem))),
	}

	uo, err := redisclient.UniversalOptionsThrough(redisclient.Spec{Config: cfg}, d)
	require.NoError(t, err)

	_, err = uo.Dialer(t.Context(), "tcp", "redis.invalid:6379")
	require.Error(t, err)
	assert.NotZero(t, far.closed.Load())
}

func TestDialersTLSHandshakeEndsAtTheConnectTimeout(t *testing.T) {
	t.Parallel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	d, err := through(t, &farSide{hosts: map[string]string{"redis.invalid:6379": ln.Addr().String()}}).Dialer("private")
	require.NoError(t, err)

	cfg := privately("redis.invalid:6379")
	cfg.TLS = tlsconfig.ClientConfig{Enabled: true, InsecureSkipVerify: true}

	uo, err := redisclient.UniversalOptionsThrough(redisclient.Spec{
		Config:         cfg,
		ConnectTimeout: 200 * time.Millisecond,
	}, d)
	require.NoError(t, err)

	start := time.Now()
	_, err = uo.Dialer(t.Context(), "tcp", "redis.invalid:6379")

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 5*time.Second)

	conn, err := ln.Accept()
	require.NoError(t, err)

	defer conn.Close()

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))

	_, err = io.Copy(io.Discard, conn)
	require.NoError(t, err, "the connection whose handshake failed is closed")
}

// failing is a dialer's backend whose dials all fail, as fail has them. It counts them.
type failing struct {
	farSide

	dials atomic.Int32
	fail  func(ctx context.Context) error
}

func (f *failing) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	f.dials.Add(1)

	return nil, f.fail(ctx)
}

func TestCommandThatCantConnectThroughADialerTriesFourTimes(t *testing.T) {
	t.Parallel()

	refusing := &failing{fail: func(context.Context) error { return syscall.ECONNREFUSED }}
	rdb := build(t, redisclient.ProviderParams{Dialers: through(t, refusing)}, privately("redis.invalid:6379"))

	require.ErrorIs(t, rdb.Ping(t.Context()).Err(), syscall.ECONNREFUSED)
	assert.EqualValues(t, 4, refusing.dials.Load(), "go-redis tries again, as it doesn't when it dials itself")

	silent := &failing{fail: func(ctx context.Context) error {
		<-ctx.Done()

		return ctx.Err()
	}}
	rdb = buildSpec(t, redisclient.ProviderParams{Dialers: through(t, silent)}, redisclient.Spec{
		Config:         privately("redis.invalid:6379"),
		ConnectTimeout: 100 * time.Millisecond,
	})

	start := time.Now()

	require.ErrorIs(t, rdb.Ping(t.Context()).Err(), context.DeadlineExceeded)
	assert.EqualValues(t, 4, silent.dials.Load())
	assert.GreaterOrEqual(t, time.Since(start), 400*time.Millisecond, "each dial has the connect timeout to itself")

	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()

	require.ErrorIs(t, rdb.Ping(ctx).Err(), context.DeadlineExceeded)
	assert.LessOrEqual(t, silent.dials.Load(), int32(4+2), "the command's own deadline bounds them all")
}

func TestCommandWhoseHandshakeIsntAnsweredTriesOnce(t *testing.T) {
	t.Parallel()

	far := &farSide{hosts: map[string]string{"redis.invalid:6379": mute(t)}}
	cfg := privately("redis.invalid:6379")
	cfg.TLS = tlsconfig.ClientConfig{Enabled: true, InsecureSkipVerify: true}

	rdb := buildSpec(t, redisclient.ProviderParams{Dialers: through(t, far)}, redisclient.Spec{
		Config:         cfg,
		ConnectTimeout: 200 * time.Millisecond,
	})

	err := rdb.Ping(soon(t)).Err()

	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.ErrorContains(t, err, "handshaking with redis.invalid:6379")
	assert.Equal(
		t,
		map[string]int{"redis.invalid:6379": 1},
		far.dialled(),
		"a handshake that isn't answered isn't tried again",
	)
}

// TestDialerLeavesNamesToTheFarSide replaces what the process's own resolver dials, so it runs alone.
func TestDialerLeavesNamesToTheFarSide(t *testing.T) { //nolint:paralleltest // it changes net.DefaultResolver.
	srv := startServer(t)
	far := &farSide{hosts: map[string]string{"redis.invalid:6379": srv.addr()}}

	preferGo, dial := net.DefaultResolver.PreferGo, net.DefaultResolver.Dial

	t.Cleanup(func() { net.DefaultResolver.PreferGo, net.DefaultResolver.Dial = preferGo, dial })

	var asked atomic.Int32

	net.DefaultResolver.PreferGo = true
	net.DefaultResolver.Dial = func(context.Context, string, string) (net.Conn, error) {
		asked.Add(1)

		return nil, errors.New("the process has no name server")
	}

	_, err := net.DefaultResolver.LookupHost(t.Context(), "redis.invalid")
	require.Error(t, err)
	require.NotZero(t, asked.Swap(0), "the resolver counts what it's asked")

	rdb := build(t, redisclient.ProviderParams{Dialers: through(t, far)}, privately("redis.invalid:6379"))

	require.NoError(t, rdb.Set(t.Context(), "greeting", "hello", 0).Err())
	assert.Zero(t, asked.Load())
	assert.Equal(t, map[string]int{"redis.invalid:6379": 1}, far.dialled())
}

func TestRedisThroughADialer(t *testing.T) {
	t.Parallel()

	srv := startServer(t)

	t.Run("commands and a subscription", func(t *testing.T) {
		t.Parallel()

		far := &farSide{hosts: map[string]string{"redis.invalid:6379": srv.addr()}}
		rdb := build(t, redisclient.ProviderParams{Dialers: through(t, far)}, privately("redis.invalid:6379"))

		require.NoError(t, rdb.Set(t.Context(), "greeting", "hello", 0).Err())

		got, err := rdb.Get(t.Context(), "greeting").Result()
		require.NoError(t, err)
		assert.Equal(t, "hello", got)
		assert.Equal(t, map[string]int{"redis.invalid:6379": 1}, far.dialled())

		sub := rdb.Subscribe(t.Context(), "news")

		defer sub.Close()

		_, err = sub.Receive(t.Context())
		require.NoError(t, err)
		require.NoError(t, rdb.Publish(t.Context(), "news", "here").Err())

		msg, err := sub.ReceiveMessage(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "here", msg.Payload)
		assert.Equal(
			t,
			map[string]int{"redis.invalid:6379": 2},
			far.dialled(),
			"a subscription has a connection of its own",
		)
	})

	t.Run("idle connections", func(t *testing.T) {
		t.Parallel()

		far := &farSide{hosts: map[string]string{"redis.invalid:6379": srv.addr()}}
		rdb := build(t, redisclient.ProviderParams{Dialers: through(t, far)}, privately("redis.invalid:6379"))

		assertReplacesLostConnections(t, single(t, rdb), far, "redis.invalid:6379", srv)
	})

	t.Run("a push to an idle connection", func(t *testing.T) {
		t.Parallel()

		far := &farSide{hosts: map[string]string{"redis.invalid:6379": srv.addr()}}
		rdb := single(
			t,
			build(t, redisclient.ProviderParams{Dialers: through(t, far)}, privately("redis.invalid:6379")),
		)
		admin := build(t, redisclient.ProviderParams{}, srv.config())
		pushed := make(pushes, 1)

		require.NoError(t, rdb.RegisterPushNotificationHandler("invalidate", pushed, false))
		require.NoError(t, rdb.Do(soon(t), "CLIENT", "TRACKING", "ON", "BCAST", "PREFIX", "pushed:").Err())
		require.NoError(t, admin.Set(soon(t), "pushed:key", "value", 0).Err())

		time.Sleep(longIdle)
		require.NoError(t, rdb.Ping(soon(t)).Err())

		select {
		case got := <-pushed:
			assert.Equal(t, []any{"invalidate", []any{"pushed:key"}}, got, "it arrives whole")
		default:
			assert.Fail(t, "the push was lost")
		}

		assert.Equal(
			t,
			map[string]int{"redis.invalid:6379": 1},
			far.dialled(),
			"a connection with a push waiting is good",
		)
	})

	t.Run("named client", func(t *testing.T) {
		t.Parallel()

		far := &farSide{hosts: map[string]string{"redis.invalid:6379": srv.addr()}}

		var got pools

		app := fxtest.New(t,
			redisclient.Module,
			redisclient.ProvideClient("orders", func() redisclient.Spec {
				return redisclient.Spec{Config: privately("redis.invalid:6379")}
			}),
			fx.Populate(&got),
			dialer.Module,
			dialer.ProvideBackend("far", func() func(string, struct{}) *farSide {
				return func(string, struct{}) *farSide { return far }
			}),
			dialer.ProvideConfig(func() dialer.Config[struct{}] { return dialer.Config[struct{}]{"private": {}} }),
		)
		app.RequireStart()

		require.NoError(t, got.Orders.Ping(t.Context()).Err())
		assert.Equal(t, map[string]int{"redis.invalid:6379": 1}, far.dialled())

		app.RequireStop()
	})
}

func TestRedisClusterThroughADialer(t *testing.T) {
	t.Parallel()

	// Each node owns half the slots, and announces a name alone, which only the far side resolves.
	nodes := map[string]server{}

	for _, name := range []string{"node1.invalid", "node2.invalid"} {
		nodes[name] = startServer(t, testcontainers.WithCmdArgs(
			"--cluster-enabled", "yes",
			"--cluster-announce-hostname", name,
			"--cluster-preferred-endpoint-type", "hostname",
		))
	}

	first, second := nodes["node1.invalid"], nodes["node2.invalid"]

	ip, err := second.ctr.ContainerIP(t.Context())
	require.NoError(t, err)

	first.cli(t, "CLUSTER", "ADDSLOTSRANGE", "0", "8191")
	second.cli(t, "CLUSTER", "ADDSLOTSRANGE", "8192", "16383")
	first.cli(t, "CLUSTER", "SET-CONFIG-EPOCH", "1")
	second.cli(t, "CLUSTER", "SET-CONFIG-EPOCH", "2")
	first.cli(t, "CLUSTER", "MEET", ip, "6379")

	require.Eventually(t, func() bool {
		for _, node := range nodes {
			slots := node.cli(t, "CLUSTER", "SLOTS")

			if !strings.Contains(node.cli(t, "CLUSTER", "INFO"), "cluster_state:ok") ||
				!strings.Contains(slots, "node1.invalid") || !strings.Contains(slots, "node2.invalid") {
				return false
			}
		}

		return true
	}, 30*time.Second, 100*time.Millisecond, "the nodes know each other by name")

	far := &farSide{hosts: map[string]string{"node1.invalid:6379": first.addr(), "node2.invalid:6379": second.addr()}}
	cfg := privately("node1.invalid:6379")
	cfg.Topology.Cluster = true

	rdb := build(t, redisclient.ProviderParams{Dialers: through(t, far)}, cfg)

	for key := range strings.SplitSeq("abcdefghijklmnop", "") {
		require.NoError(t, rdb.Set(t.Context(), key, key, 0).Err(), key)

		got, getErr := rdb.Get(t.Context(), key).Result()
		require.NoError(t, getErr, key)
		assert.Equal(t, key, got)
	}

	for name, node := range nodes {
		assert.Regexp(t, `[1-9]\d*\s*$`, node.cli(t, "DBSIZE"), "%s holds some of the keys", name)
		assert.NotZero(t, far.dialled()[name+":6379"], name)
	}

	assert.Len(t, far.dialled(), 2, "no address but the two was dialled")

	cluster, isCluster := rdb.(*redis.ClusterClient)
	require.True(t, isCluster)

	for name, node := range nodes {
		client, nodeErr := cluster.MasterForKey(
			soon(t),
			map[string]string{"node1.invalid": "b", "node2.invalid": "a"}[name],
		)
		require.NoError(t, nodeErr)
		require.Equal(t, name+":6379", client.Options().Addr)

		assertReplacesLostConnections(t, client, far, name+":6379", node)
	}
}

func TestRedisSentinelThroughADialer(t *testing.T) {
	t.Parallel()

	primary := startServer(t)

	ip, err := primary.ctr.ContainerIP(t.Context())
	require.NoError(t, err)

	// The Sentinel knows the primary by a name, which it gives out as it is, and which only it and the far side resolve.
	sentinel, err := testcontainers.Run(t.Context(), image,
		testcontainers.WithExposedPorts("26379/tcp"),
		testcontainers.WithCmd("sh", "-c", "echo '"+ip+" primary.invalid' >> /etc/hosts && "+
			"printf 'port 26379\\nsentinel resolve-hostnames yes\\nsentinel announce-hostnames yes\\n"+
			"sentinel monitor main primary.invalid 6379 1\\n' > /tmp/sentinel.conf && "+
			"exec redis-sentinel /tmp/sentinel.conf"),
		testcontainers.WithWaitStrategy(wait.ForLog("+monitor master main")),
	)
	testcontainers.CleanupContainer(t, sentinel)
	require.NoError(t, err)

	sentinelAddr, err := sentinel.PortEndpoint(t.Context(), "26379/tcp", "")
	require.NoError(t, err)

	far := &farSide{hosts: map[string]string{
		"sentinel.invalid:26379": sentinelAddr,
		"primary.invalid:6379":   primary.addr(),
	}}
	cfg := privately("sentinel.invalid:26379")
	cfg.Topology.MasterName = "main"

	rdb := build(t, redisclient.ProviderParams{Dialers: through(t, far)}, cfg)

	require.NoError(t, rdb.Set(t.Context(), "greeting", "hello", 0).Err())
	assert.Regexp(t, `1\s*$`, primary.cli(t, "DBSIZE"), "the key is on the primary")

	dialled := far.dialled()
	assert.NotZero(t, dialled["sentinel.invalid:26379"])
	assert.NotZero(t, dialled["primary.invalid:6379"])
	assert.Len(t, dialled, 2, "no address but the two was dialled")

	// The Sentinel closes its connections too, and is asked for the primary again when the primary's are replaced.
	code, _, err := sentinel.Exec(t.Context(), []string{"redis-cli", "-p", "26379", "CLIENT", "KILL", "TYPE", "normal"})
	require.NoError(t, err)
	require.Zero(t, code)

	assertReplacesLostConnections(t, single(t, rdb), far, "primary.invalid:6379", primary)
}

// longIdle is long enough for a connection to be checked before it's reused, which it is after a second.
const longIdle = 1100 * time.Millisecond

// single returns rdb as the client of a single node, or of a primary behind Sentinels.
func single(t *testing.T, rdb redis.UniversalClient) *redis.Client {
	t.Helper()

	client, isSingle := rdb.(*redis.Client)
	require.True(t, isSingle)

	return client
}

// soon returns a context that bounds one command.
func soon(t *testing.T) context.Context {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)

	return ctx
}

// pushes takes the pushes a client is sent.
type pushes chan []any

func (p pushes) HandlePushNotification(_ context.Context, _ push.NotificationHandlerContext, got []any) error {
	p <- got

	return nil
}

// assertReplacesLostConnections checks that rdb, which reaches srv at addr on the far side, keeps the idle connections
// that still work, and that no command fails on the ones srv has closed.
func assertReplacesLostConnections(t *testing.T, rdb *redis.Client, far *farSide, addr string, srv server) {
	t.Helper()

	// More than the four attempts go-redis makes at a command, each of which can take a dead connection, and fewer than
	// the ten a pool allows.
	const idle = 8

	first := connectionIDs(t, rdb, idle)
	dialled := far.dialled()[addr]

	time.Sleep(longIdle)
	connectionIDs(t, rdb, idle)
	assert.Equal(t, dialled, far.dialled()[addr], "the connections that still work are used again")

	admin := build(t, redisclient.ProviderParams{}, srv.config())

	for _, id := range first {
		require.NoError(t, admin.ClientKillByFilter(soon(t), "ID", strconv.FormatInt(id, 10)).Err())
	}

	time.Sleep(longIdle)

	for range 2 * idle {
		require.NoError(t, rdb.Ping(soon(t)).Err(), "a command after the server closed the idle connections")
	}

	for _, id := range connectionIDs(t, rdb, idle) {
		assert.NotContains(t, first, id, "a connection the server closed is replaced")
	}
}

// connectionIDs runs a command on each of n of rdb's connections at once, and returns the server's IDs for them.
func connectionIDs(t *testing.T, rdb *redis.Client, n int) []int64 {
	t.Helper()

	ids, conns := make([]int64, n), make([]*redis.Conn, n)

	for i := range conns {
		conns[i] = rdb.Conn()

		id, err := conns[i].ClientID(soon(t)).Result()
		require.NoError(t, err)

		ids[i] = id
	}

	for _, conn := range conns {
		require.NoError(t, conn.Close())
	}

	return ids
}

func TestRedisTLSThroughADialer(t *testing.T) {
	t.Parallel()

	srv, caPath := startTLSServer(t, "redis.invalid")
	far := &farSide{hosts: map[string]string{"redis.invalid:6379": srv.addr(), "other.invalid:6379": srv.addr()}}
	dialers := through(t, far)

	cfg := privately("redis.invalid:6379")
	cfg.TLS = tlsconfig.ClientConfig{Enabled: true, CA: fileURI[[]byte](caPath)}

	require.NoError(t, build(t, redisclient.ProviderParams{Dialers: dialers}, cfg).Ping(t.Context()).Err())
	assert.Equal(t, map[string]int{"redis.invalid:6379": 1}, far.dialled())

	cfg.Topology.Addrs = []string{"other.invalid:6379"}

	err := build(t, redisclient.ProviderParams{Dialers: dialers}, cfg).Ping(t.Context()).Err()
	require.Error(t, err)

	hostErr, isHostErr := errors.AsType[x509.HostnameError](err)
	require.True(t, isHostErr, "%v", err)
	assert.Equal(t, "other.invalid", hostErr.Host)
}
