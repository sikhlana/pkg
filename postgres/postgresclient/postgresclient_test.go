package postgresclient_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/postgres/postgresclient"
	"go.saifmahmud.name/pkg/postgres/postgresfaults"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// image is the Postgres image the integration tests run.
const image = "postgres:17-alpine"

// server is a Postgres container's address.
type server struct {
	host string
	port int
}

// config returns a Config for the server as the superuser app, with password apppass, in database orders.
func (s server) config() postgresclient.Config {
	return postgresclient.Config{
		Host:     s.host,
		Port:     s.port,
		User:     "app",
		Password: configvalue.Literal("apppass"),
		Database: "orders",
	}
}

// spec returns a Spec for the server's admin connection, with the default settings.
func (s server) spec() postgresclient.Spec {
	return postgresclient.Spec{Config: s.config()}
}

// startServer starts a Postgres container with opts, skipping under -short, and terminates it at the end of the test.
func startServer(t *testing.T, opts ...testcontainers.ContainerCustomizer) server {
	t.Helper()

	if testing.Short() {
		t.Skip("starts a Postgres container")
	}

	ctr, err := tcpostgres.Run(t.Context(), image, append([]testcontainers.ContainerCustomizer{
		tcpostgres.WithUsername("app"),
		tcpostgres.WithPassword("apppass"),
		tcpostgres.WithDatabase("orders"),
		tcpostgres.BasicWaitStrategies(),
	}, opts...)...)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	host, err := ctr.Host(t.Context())
	require.NoError(t, err)

	port, err := ctr.MappedPort(t.Context(), "5432/tcp")
	require.NoError(t, err)

	return server{host: host, port: int(port.Num())}
}

// exec runs sql on pool and fails the test on an error.
func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()

	_, err := pool.Exec(t.Context(), sql, args...)
	require.NoError(t, err)
}

// The environment test sets process-wide variables, so the tests sharing its server don't run in parallel.
func TestPostgres(t *testing.T) {
	srv := startServer(t)

	t.Run("ping and query", func(t *testing.T) {
		pool := build(t, postgresclient.ProviderParams{}, srv.config())

		require.NoError(t, pool.Ping(t.Context()))

		var got int

		require.NoError(t, pool.QueryRow(t.Context(), "SELECT $1::int + 1", 41).Scan(&got))
		assert.Equal(t, 42, got)
	})

	t.Run("rotated password", func(t *testing.T) {
		admin := build(t, postgresclient.ProviderParams{}, srv.config())
		exec(t, admin, "CREATE ROLE rotating LOGIN PASSWORD 'first'")

		dir := t.TempDir()
		cfg := srv.config()
		cfg.User = "rotating"
		cfg.Password = fileURI[string](writeFile(t, dir, "password", "first\n"))

		pool := buildSpec(t, postgresclient.ProviderParams{}, postgresclient.Spec{
			Config:         cfg,
			ReloadInterval: time.Millisecond,
		})

		held, err := pool.Acquire(t.Context())
		require.NoError(t, err)

		defer held.Release()

		exec(t, admin, "ALTER ROLE rotating PASSWORD 'second'")
		writeFile(t, dir, "password", "second\n")

		// The held connection is busy, so each Exec opens a new one, authenticating with the password read then.
		assert.Eventually(t, func() bool {
			_, execErr := pool.Exec(t.Context(), "SELECT 1")

			return execErr == nil
		}, 5*time.Second, 10*time.Millisecond)

		_, err = held.Exec(t.Context(), "SELECT 1")
		require.NoError(t, err, "the connection opened before the rotation keeps working")
	})

	t.Run("bad password", func(t *testing.T) {
		cfg := srv.config()
		cfg.Password = configvalue.Literal("wr0ng-passw0rd")

		var got pools

		app := fx.New(
			fx.NopLogger,
			postgresclient.Module,
			postgresclient.ProvideClient(
				"orders",
				func() postgresclient.Spec { return postgresclient.Spec{Config: cfg} },
			),
			fx.Populate(&got),
		)

		err := app.Start(t.Context())

		require.Error(t, err)
		assert.Contains(t, err.Error(), `"orders"`)
		assert.Contains(t, err.Error(), srv.host)
		assert.NotContains(t, err.Error(), "wr0ng-passw0rd")

		got.Orders.Close()
	})

	t.Run("environment ignored", func(t *testing.T) {
		missing := t.TempDir() + "/missing.crt"

		t.Setenv("PGHOST", "evil.invalid")
		t.Setenv("PGPORT", "1")
		t.Setenv("PGUSER", "evil")
		t.Setenv("PGPASSWORD", "evil")
		t.Setenv("PGDATABASE", "evil")
		t.Setenv("PGOPTIONS", "-c search_path=evil")
		t.Setenv("PGAPPNAME", "evil")
		t.Setenv("PGSSLMODE", "verify-full")
		t.Setenv("PGSSLROOTCERT", missing)

		pool := buildSpec(t, postgresclient.ProviderParams{}, postgresclient.Spec{
			Config: srv.config(),
			Params: map[string]string{"application_name": "orders-test"},
		})

		var user, appName, searchPath string

		var ssl bool

		require.NoError(t, pool.QueryRow(t.Context(), `
			SELECT current_user, current_setting('application_name'), current_setting('search_path'), ssl
			FROM pg_stat_ssl WHERE pid = pg_backend_pid()`).Scan(&user, &appName, &searchPath, &ssl))

		assert.Equal(t, "app", user)
		assert.Equal(t, "orders-test", appName)
		assert.NotContains(t, searchPath, "evil")
		assert.False(t, ssl)
	})

	t.Run("traced query", func(t *testing.T) {
		rec := newTelemetryRecorder(t)
		pool := build(t, postgresclient.ProviderParams{TracerProvider: rec.tp}, srv.config())

		ctx, parent := rec.tp.Tracer("test").Start(t.Context(), "parent")

		var got string

		require.NoError(t, pool.QueryRow(ctx, "SELECT $1::text", "s3cret-param").Scan(&got))
		parent.End()

		var sawSQL bool

		for _, span := range rec.spans.Ended() {
			for _, attr := range span.Attributes() {
				assert.NotContains(
					t,
					attr.Value.String(),
					"s3cret-param",
					"span %q, attribute %s",
					span.Name(),
					attr.Key,
				)

				if attr.Value.String() == "SELECT $1::text" {
					sawSQL = true
				}
			}
		}

		assert.True(t, sawSQL, "a span carries the SQL text")
	})

	t.Run("stop bounded by its context", func(t *testing.T) {
		var (
			got            pools
			stopLoggedName atomic.Bool
		)

		app := fx.New(
			fx.WithLogger(func() fxevent.Logger {
				return eventFunc(func(e fxevent.Event) {
					if stopped, ok := e.(*fxevent.OnStopExecuted); ok && stopped.Err != nil &&
						strings.Contains(stopped.Err.Error(), `closing client "orders"`) {
						stopLoggedName.Store(true)
					}
				})
			}),
			postgresclient.Module,
			postgresclient.ProvideClient("orders", srv.spec),
			fx.Populate(&got),
		)
		require.NoError(t, app.Start(t.Context()))

		held, err := got.Orders.Acquire(t.Context())
		require.NoError(t, err)

		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()

		start := time.Now()
		err = app.Stop(ctx)

		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, time.Since(start), 2*time.Second, "a held connection doesn't hang stop")
		// fx gives up at the deadline whatever a hook does; the hook returning, rather than blocking for good, is what
		// lets fx record its failure.
		assert.Eventually(t, stopLoggedName.Load, time.Second, 10*time.Millisecond, "the stop failure names the client")

		held.Release()

		assert.Eventually(t, func() bool {
			return got.Orders.Ping(t.Context()) != nil
		}, 5*time.Second, 10*time.Millisecond, "the pool closes once the connection is released")
	})

	t.Run("failed query records the code, not the message", func(t *testing.T) {
		rec := newTelemetryRecorder(t)
		pool := build(t, postgresclient.ProviderParams{TracerProvider: rec.tp}, srv.config())

		ctx, parent := rec.tp.Tracer("test").Start(t.Context(), "parent")

		var got string

		require.Error(t, pool.QueryRow(ctx, "SELECT $1::uuid::text", "tenant-42-secret").Scan(&got))
		parent.End()

		assertCodeNotMessage(t, rec.spans.Ended(), "tenant-42-secret", "22P02")
	})

	t.Run("duplicate key classifies", func(t *testing.T) {
		var got pools

		app := fxtest.New(t,
			postgresclient.Module,
			postgresclient.ProvideClient("orders", srv.spec),
			fx.Populate(&got),
		)
		app.RequireStart()

		exec(t, got.Orders, "CREATE TABLE users (email text CONSTRAINT users_email_key UNIQUE)")
		exec(t, got.Orders, "INSERT INTO users (email) VALUES ($1)", "alice@example.com")

		_, err := got.Orders.Exec(t.Context(), "INSERT INTO users (email) VALUES ($1)", "alice@example.com")

		app.RequireStop()

		pgErr, isPgErr := errors.AsType[*pgconn.PgError](err)

		require.True(t, isPgErr)
		require.Contains(t, pgErr.Detail, "alice@example.com", "the driver's error carries the value")

		err = postgresfaults.From(err)

		require.ErrorIs(t, err, faults.ErrUniqueViolation)
		assert.NotContains(t, err.Error(), pgErr.Detail)
		assert.NotContains(t, err.Error(), pgErr.Message)

		fault, isFault := errors.AsType[*postgresfaults.Error](err)

		require.True(t, isFault)
		assert.Equal(t, "users_email_key", fault.Constraint())
	})

	t.Run("named client", func(t *testing.T) {
		rec := newTelemetryRecorder(t)

		var got pools

		app := fxtest.New(t,
			postgresclient.Module,
			fx.Supply(fx.Annotate(rec.mp, fx.As(new(metric.MeterProvider)))),
			postgresclient.ProvideClient("orders", srv.spec),
			fx.Populate(&got),
		)
		app.RequireStart()

		held, err := got.Orders.Acquire(t.Context())
		require.NoError(t, err)

		inUse, found := int64Value(rec.collect(t)["pgxpool.acquired_connections"],
			semconv.DBClientConnectionPoolName("orders"))

		held.Release()

		require.True(t, found)
		assert.Equal(t, int64(1), inUse)

		app.RequireStop()

		require.Error(t, got.Orders.Ping(t.Context()), "the pool is closed on stop")
		assert.NotContains(
			t,
			rec.collect(t),
			"pgxpool.acquired_connections",
			"the pool metrics are unregistered on stop",
		)
	})
}

func TestPostgresTrustAuthentication(t *testing.T) {
	t.Parallel()

	srv := startServer(t, testcontainers.WithEnv(map[string]string{"POSTGRES_HOST_AUTH_METHOD": "trust"}))

	cfg := srv.config()
	cfg.Password = configvalue.String{}

	require.NoError(t, build(t, postgresclient.ProviderParams{}, cfg).Ping(t.Context()))
}

func TestPostgresTLS(t *testing.T) {
	t.Parallel()

	ca := newAuthority(t)
	caPath, certPath, keyPath := ca.issue(t, t.TempDir(), "db.invalid")

	srv := startServer(t,
		tcpostgres.WithSSLCert(caPath, certPath, keyPath),
		testcontainers.WithCmdArgs(
			"-c", "ssl=on",
			"-c", "ssl_cert_file=/tmp/testcontainers-go/postgres/server.cert",
			"-c", "ssl_key_file=/tmp/testcontainers-go/postgres/server.key",
		),
	)

	t.Run("private CA", func(t *testing.T) {
		t.Parallel()

		cfg := srv.config()
		cfg.TLS = tlsconfig.ClientConfig{Enabled: true, CA: fileURI[[]byte](caPath)}

		pool := build(t, postgresclient.ProviderParams{}, cfg)

		var ssl bool

		require.NoError(t, pool.QueryRow(t.Context(),
			"SELECT ssl FROM pg_stat_ssl WHERE pid = pg_backend_pid()").Scan(&ssl))
		assert.True(t, ssl)
	})

	t.Run("IP host without a server name", func(t *testing.T) {
		t.Parallel()

		cfg := srv.config()
		cfg.Host = "127.0.0.1"
		cfg.TLS = tlsconfig.ClientConfig{Enabled: true, CA: fileURI[[]byte](caPath)}

		require.NoError(t, build(t, postgresclient.ProviderParams{}, cfg).Ping(t.Context()),
			"the certificate carries the IP address, so the host verifies it")
	})

	t.Run("through a dialer", func(t *testing.T) {
		t.Parallel()

		cfg := srv.config()
		cfg.TLS = tlsconfig.ClientConfig{Enabled: true, CA: fileURI[[]byte](caPath)}

		assertVerifiesHosts(t, srv, cfg)
	})

	t.Run("no plaintext fallback", func(t *testing.T) {
		t.Parallel()

		other := writeFile(t, t.TempDir(), "other.pem", string(newAuthority(t).pem))

		cfg := srv.config()
		cfg.TLS = tlsconfig.ClientConfig{Enabled: true, CA: fileURI[[]byte](other)}

		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()

		err := build(t, postgresclient.ProviderParams{}, cfg).Ping(ctx)

		require.Error(t, err)
		assert.True(
			t,
			strings.Contains(err.Error(), "tls") || strings.Contains(err.Error(), "certificate"),
			err.Error(),
		)
	})
}

// eventFunc adapts a function to an fxevent.Logger.
type eventFunc func(fxevent.Event)

// LogEvent calls the function.
func (f eventFunc) LogEvent(e fxevent.Event) {
	f(e)
}
