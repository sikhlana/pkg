package redisclient_test

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/redis/redisclient"
	"go.saifmahmud.name/pkg/redis/redisfaults"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// image is the Redis image the integration tests run.
const image = "redis:7.4-alpine"

// server is a Redis container and its address.
type server struct {
	ctr  *tcredis.RedisContainer
	host string
	port int
}

// config returns a Config for the server's address alone.
func (s server) config() redisclient.Config {
	return redisclient.Config{
		Topology: redisclient.Topology{Addrs: []string{net.JoinHostPort(s.host, strconv.Itoa(s.port))}},
	}
}

// spec returns a Spec for the server's address alone, with the default settings.
func (s server) spec() redisclient.Spec {
	return redisclient.Spec{Config: s.config()}
}

// cli runs redis-cli with args in the container and returns its output, failing the test on a non-zero exit.
func (s server) cli(t *testing.T, args ...string) string {
	t.Helper()

	code, out, err := s.ctr.Exec(t.Context(), append([]string{"redis-cli"}, args...))
	require.NoError(t, err)

	text, err := io.ReadAll(out)
	require.NoError(t, err)
	require.Zero(t, code, string(text))

	return string(text)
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

func TestRedis(t *testing.T) {
	t.Parallel()

	srv := startServer(t)

	t.Run("ping and command", func(t *testing.T) {
		t.Parallel()

		rdb := build(t, redisclient.ProviderParams{}, srv.config())

		require.NoError(t, rdb.Ping(t.Context()).Err())
		require.NoError(t, rdb.Set(t.Context(), "greeting", "hello", 0).Err())

		got, err := rdb.Get(t.Context(), "greeting").Result()
		require.NoError(t, err)
		assert.Equal(t, "hello", got)
	})

	t.Run("context deadline ends a blocking command", func(t *testing.T) {
		t.Parallel()

		rdb := build(t, redisclient.ProviderParams{}, srv.config())

		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()

		start := time.Now()
		err := rdb.BLPop(ctx, 0, "nothing-arrives").Err()

		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, time.Since(start), 2*time.Second)
	})

	t.Run("user without a password", func(t *testing.T) {
		t.Parallel()

		srv.cli(t, "ACL", "SETUSER", "limited", "on", "nopass", "~*", "+ping", "+get")

		cfg := srv.config()
		cfg.User = "limited"

		rdb := build(t, redisclient.ProviderParams{}, cfg)

		require.NoError(t, rdb.Ping(t.Context()).Err())
		require.ErrorContains(t, rdb.Set(t.Context(), "limited", "value", 0).Err(), "NOPERM",
			"the client is the configured user, not the default one")
	})

	t.Run("a saturated pool waits for the context", func(t *testing.T) {
		t.Parallel()

		cfg := srv.config()
		cfg.Pool.MaxConns = 1

		rdb := build(t, redisclient.ProviderParams{}, cfg)

		blocking, cancelBlocking := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancelBlocking()

		go func() { _ = rdb.BLPop(blocking, 0, "saturated").Err() }()

		require.Eventually(t, func() bool {
			return rdb.PoolStats().TotalConns == 1 && rdb.PoolStats().IdleConns == 0
		}, time.Second, 5*time.Millisecond)

		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()

		err := rdb.Ping(ctx).Err()

		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.NotErrorIs(t, err, redis.ErrPoolTimeout)
	})

	t.Run("user with an empty password", func(t *testing.T) {
		t.Parallel()

		srv.cli(t, "ACL", "SETUSER", "limited-empty", "on", "nopass", "~*", "+ping", "+get")

		cfg := srv.config()
		cfg.User = "limited-empty"
		cfg.Password = configvalue.Literal("")

		rdb := build(t, redisclient.ProviderParams{}, cfg)

		require.NoError(t, rdb.Ping(t.Context()).Err())
		require.ErrorContains(t, rdb.Set(t.Context(), "limited", "value", 0).Err(), "NOPERM",
			"a set but empty password still authenticates as the configured user")
	})

	t.Run("failed command with no error code", func(t *testing.T) {
		t.Parallel()

		rec := newTelemetryRecorder(t)
		rdb := build(t, redisclient.ProviderParams{TracerProvider: rec.tp}, srv.config())

		ctx, parent := rec.tp.Tracer("test").Start(t.Context(), "parent")
		err := rdb.Eval(ctx, "return redis.error_reply('alice@example.com not allowed')", nil).Err()

		parent.End()

		require.ErrorContains(t, err, "alice@example.com")
		assertCodeNotMessage(t, rec.spans.Ended(), "alice", "")
	})

	t.Run("traced command", func(t *testing.T) {
		t.Parallel()

		rec := newTelemetryRecorder(t)
		rdb := build(t, redisclient.ProviderParams{TracerProvider: rec.tp}, srv.config())

		ctx, parent := rec.tp.Tracer("test").Start(t.Context(), "parent")
		require.NoError(t, rdb.Set(ctx, "session:42", "secret", 0).Err())
		parent.End()

		var sawSet bool

		for _, span := range rec.spans.Ended() {
			if span.Name() == "set" {
				sawSet = true
			}

			for _, attr := range span.Attributes() {
				assert.NotContains(t, attr.Value.String(), "session:42", "span %q, attribute %s", span.Name(), attr.Key)
				assert.NotContains(t, attr.Value.String(), "secret", "span %q, attribute %s", span.Name(), attr.Key)
			}
		}

		assert.True(t, sawSet, "a span names the command")
	})

	t.Run("failed command records the prefix, not the message", func(t *testing.T) {
		t.Parallel()

		rec := newTelemetryRecorder(t)
		rdb := build(t, redisclient.ProviderParams{TracerProvider: rec.tp}, srv.config())

		ctx, parent := rec.tp.Tracer("test").Start(t.Context(), "parent")
		err := rdb.Do(ctx, "NOSUCHCMD", "session:42-secret").Err()

		parent.End()

		require.ErrorContains(t, err, "session:42-secret", "the caller still gets the whole reply")
		assertCodeNotMessage(t, rec.spans.Ended(), "secret", "ERR")
	})

	t.Run("wrong type classifies", func(t *testing.T) {
		t.Parallel()

		var got pools

		app := fxtest.New(t,
			redisclient.Module,
			redisclient.ProvideClient("orders", srv.spec),
			fx.Populate(&got),
		)
		app.RequireStart()

		require.NoError(t, got.Orders.HSet(t.Context(), "cart:42", "item", "book").Err())

		reply := got.Orders.Get(t.Context(), "cart:42").Err()

		app.RequireStop()

		require.Error(t, reply)
		require.Greater(t, len(reply.Error()), len("WRONGTYPE"), "the reply carries text beyond its code")

		err := redisfaults.From(reply)

		require.ErrorIs(t, err, redisfaults.ErrWrongType)
		assert.NotContains(t, err.Error(), reply.Error())

		fault, isFault := errors.AsType[*redisfaults.Error](err)

		require.True(t, isFault)
		assert.Equal(t, "WRONGTYPE", fault.FaultCode())
	})

	t.Run("named client", func(t *testing.T) {
		t.Parallel()

		rec := newTelemetryRecorder(t)

		var got pools

		app := fxtest.New(t,
			redisclient.Module,
			fx.Supply(fx.Annotate(rec.mp, fx.As(new(metric.MeterProvider)))),
			redisclient.ProvideClient("orders", srv.spec),
			fx.Populate(&got),
		)
		app.RequireStart()

		require.NoError(t, got.Orders.Set(t.Context(), "named", "value", 0).Err())

		held := got.Orders.(*redis.Client).Conn()
		require.NoError(t, held.Ping(t.Context()).Err())

		metrics := rec.collect(t)
		pool := semconv.DBClientConnectionPoolName("orders")
		used := 0

		for _, p := range points(metrics["db.client.connections.usage"], pool) {
			if state, found := p.Attributes.Value("state"); found && state.AsString() == "used" {
				used = int(p.Value)
			}
		}

		require.NoError(t, held.Close())
		assert.Equal(t, 1, used, "a connection in use")
		assert.True(t, hasHistogram(metrics["db.client.connections.use_time"], pool), "the command's duration")

		app.RequireStop()

		require.ErrorIs(t, got.Orders.Ping(t.Context()).Err(), redis.ErrClosed, "the client is closed on stop")
		// redisotel unregisters on a goroutine of its own once stop closes its channel.
		assert.Eventually(t, func() bool {
			_, found := rec.collect(t)["db.client.connections.usage"]

			return !found
		}, time.Second, 10*time.Millisecond, "the pool metrics are unregistered on stop")
	})
}

func TestRedisPassword(t *testing.T) {
	t.Parallel()

	srv := startServer(t, testcontainers.WithCmdArgs("--requirepass", "first"))

	t.Run("rotated password", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		cfg := srv.config()
		cfg.Password = fileURI[string](writeFile(t, dir, "password", "first\n"))

		rdb := buildSpec(t, redisclient.ProviderParams{}, redisclient.Spec{
			Config:         cfg,
			ReloadInterval: time.Millisecond,
		})

		// Held, the connection leaves the pool empty, so each later command opens a new one.
		held := rdb.(*redis.Client).Conn()

		defer held.Close()

		require.NoError(t, held.Ping(t.Context()).Err())
		require.NoError(t, held.ConfigSet(t.Context(), "requirepass", "second").Err())
		writeFile(t, dir, "password", "second\n")

		assert.Eventually(t, func() bool {
			return rdb.Ping(t.Context()).Err() == nil
		}, 5*time.Second, 10*time.Millisecond)

		require.NoError(t, held.Ping(t.Context()).Err(), "the connection opened before the rotation keeps working")
		require.NoError(t, held.ConfigSet(t.Context(), "requirepass", "first").Err())
	})

	t.Run("bad password", func(t *testing.T) {
		t.Parallel()

		cfg := srv.config()
		cfg.Password = configvalue.Literal("wr0ng-passw0rd")

		var got pools

		app := fx.New(
			fx.NopLogger,
			redisclient.Module,
			redisclient.ProvideClient("orders", func() redisclient.Spec { return redisclient.Spec{Config: cfg} }),
			fx.Populate(&got),
		)

		err := app.Start(t.Context())

		require.Error(t, err)
		assert.Contains(t, err.Error(), `"orders"`)
		assert.NotContains(t, err.Error(), "wr0ng-passw0rd")

		_ = got.Orders.Close()
	})
}

func TestRedisClusterBehindOneEndpoint(t *testing.T) {
	t.Parallel()

	srv := startServer(t, testcontainers.WithCmdArgs("--cluster-enabled", "yes"))

	// One node owns every slot and announces the address the test process reaches it on, so redirects resolve.
	srv.cli(t, "CLUSTER", "ADDSLOTSRANGE", "0", "16383")
	srv.cli(t, "CONFIG", "SET", "cluster-announce-ip", "127.0.0.1")
	srv.cli(t, "CONFIG", "SET", "cluster-announce-port", strconv.Itoa(srv.port))

	require.Eventually(t, func() bool {
		return strings.Contains(srv.cli(t, "CLUSTER", "INFO"), "cluster_state:ok")
	}, 10*time.Second, 50*time.Millisecond)

	cfg := srv.config()
	cfg.Topology.Cluster = true

	rdb := build(t, redisclient.ProviderParams{}, cfg)
	require.IsType(t, &redis.ClusterClient{}, rdb)

	for _, key := range []string{"a", "b", "c", "d"} {
		require.NoError(t, rdb.Set(t.Context(), key, key, 0).Err())
	}

	got, err := rdb.Get(t.Context(), "c").Result()
	require.NoError(t, err)
	assert.Equal(t, "c", got)

	t.Run("named client used before start", func(t *testing.T) {
		t.Parallel()

		rec := newTelemetryRecorder(t)

		app := fxtest.New(t,
			redisclient.Module,
			fx.Supply(fx.Annotate(rec.mp, fx.As(new(metric.MeterProvider)))),
			redisclient.ProvideClient("orders", func() redisclient.Spec { return redisclient.Spec{Config: cfg} }),
			// A constructor that uses the client runs before start, creating the cluster's nodes.
			fx.Invoke(func(p pools) error { return p.Orders.Set(t.Context(), "early", "1", 0).Err() }),
		)
		app.RequireStart()
		defer app.RequireStop()

		usage := points(rec.collect(t)["db.client.connections.usage"], semconv.DBClientConnectionPoolName("orders"))
		assert.NotEmpty(t, usage, "the node created before start reports its pool")
	})
}

func TestRedisTLS(t *testing.T) {
	t.Parallel()

	srv, caPath := startTLSServer(t)

	cfg := srv.config()
	cfg.TLS = tlsconfig.ClientConfig{Enabled: true, CA: fileURI[[]byte](caPath)}

	require.NoError(t, build(t, redisclient.ProviderParams{}, cfg).Ping(t.Context()).Err())

	cfg.Topology.Addrs = []string{net.JoinHostPort("127.0.0.1", strconv.Itoa(srv.port))}

	require.NoError(t, build(t, redisclient.ProviderParams{}, cfg).Ping(t.Context()).Err(),
		"the certificate carries the IP address, so the host verifies it")
}

// startTLSServer starts a Redis container that takes only TLS, with a certificate for localhost, 127.0.0.1 and names,
// and returns it with the path of its CA.
func startTLSServer(t *testing.T, names ...string) (server, string) {
	t.Helper()

	caPath, certPath, keyPath := newAuthority(t).issue(t, t.TempDir(), names...)

	srv := startServer(t,
		testcontainers.WithFiles(
			testcontainers.ContainerFile{HostFilePath: caPath, ContainerFilePath: "/tls/ca.pem", FileMode: 0o644},
			testcontainers.ContainerFile{HostFilePath: certPath, ContainerFilePath: "/tls/server.crt", FileMode: 0o644},
			testcontainers.ContainerFile{HostFilePath: keyPath, ContainerFilePath: "/tls/server.key", FileMode: 0o644},
		),
		testcontainers.WithCmdArgs(
			"--port", "0",
			"--tls-port", "6379",
			"--tls-cert-file", "/tls/server.crt",
			"--tls-key-file", "/tls/server.key",
			"--tls-ca-cert-file", "/tls/ca.pem",
			"--tls-auth-clients", "no",
		),
	)

	return srv, caPath
}

// hasHistogram reports whether m holds a float64 histogram data point whose attributes include attr.
func hasHistogram(m metricdata.Metrics, attr attribute.KeyValue) bool {
	data, isHistogram := m.Data.(metricdata.Histogram[float64])

	if !isHistogram {
		return false
	}

	for _, p := range data.DataPoints {
		if v, found := p.Attributes.Value(attr.Key); found && v == attr.Value && p.Count > 0 {
			return true
		}
	}

	return false
}
