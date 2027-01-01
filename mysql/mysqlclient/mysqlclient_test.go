package mysqlclient_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/mysql/mysqlclient"
	"go.saifmahmud.name/pkg/mysql/mysqlfaults"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// image is the MySQL image the integration tests run.
const image = "mysql:8.4"

// server is a MySQL container's address.
type server struct {
	host string
	port int
}

// config returns a Config for the server as root, with password apppass, in database orders.
func (s server) config() mysqlclient.Config {
	return mysqlclient.Config{
		Host:     s.host,
		Port:     s.port,
		User:     "root",
		Password: configvalue.Literal("apppass"),
		Database: "orders",
	}
}

// spec returns a Spec for the server as root, with the default settings.
func (s server) spec() mysqlclient.Spec {
	return mysqlclient.Spec{Config: s.config()}
}

// startServer starts a MySQL container with opts, skipping under -short, and terminates it at the end of the test.
func startServer(t *testing.T, opts ...testcontainers.ContainerCustomizer) server {
	t.Helper()

	if testing.Short() {
		t.Skip("starts a MySQL container")
	}

	ctr, err := tcmysql.Run(t.Context(), image, append([]testcontainers.ContainerCustomizer{
		tcmysql.WithUsername("app"),
		tcmysql.WithPassword("apppass"),
		tcmysql.WithDatabase("orders"),
	}, opts...)...)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	host, err := ctr.Host(t.Context())
	require.NoError(t, err)

	port, err := ctr.MappedPort(t.Context(), "3306/tcp")
	require.NoError(t, err)

	return server{host: host, port: int(port.Num())}
}

// exec runs query on db and fails the test on an error.
func exec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()

	_, err := db.ExecContext(t.Context(), query, args...)
	require.NoError(t, err)
}

func TestMySQL(t *testing.T) {
	t.Parallel()

	srv := startServer(t)

	t.Run("ping and query", func(t *testing.T) {
		t.Parallel()

		db := build(t, mysqlclient.ProviderParams{}, srv.config())

		require.NoError(t, db.PingContext(t.Context()))

		var got int

		require.NoError(t, db.QueryRowContext(t.Context(), "SELECT ? + 1", 41).Scan(&got))
		assert.Equal(t, 42, got)
	})

	t.Run("times scan in UTC", func(t *testing.T) {
		t.Parallel()

		db := build(t, mysqlclient.ProviderParams{}, srv.config())

		var got time.Time

		require.NoError(t, db.QueryRowContext(t.Context(), "SELECT CAST('2026-12-07 10:30:00' AS DATETIME)").Scan(&got))
		assert.Equal(t, time.UTC, got.Location())
		assert.Equal(t, time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC), got)
	})

	t.Run("session variables", func(t *testing.T) {
		t.Parallel()

		db := buildSpec(t, mysqlclient.ProviderParams{}, mysqlclient.Spec{
			Config: srv.config(),
			Params: map[string]string{"time_zone": "'+02:00'", "sql_mode": "'ANSI_QUOTES'"},
		})

		var zone, mode string

		require.NoError(t, db.QueryRowContext(t.Context(), "SELECT @@session.time_zone, @@session.sql_mode").
			Scan(&zone, &mode))
		assert.Equal(t, "+02:00", zone)
		assert.Equal(t, "ANSI_QUOTES", mode)
	})

	t.Run("rotated password", func(t *testing.T) {
		t.Parallel()

		admin := build(t, mysqlclient.ProviderParams{}, srv.config())
		exec(t, admin, "CREATE USER 'rotating'@'%' IDENTIFIED BY 'first'")

		dir := t.TempDir()
		cfg := srv.config()
		cfg.User = "rotating"
		cfg.Database = ""
		cfg.Password = fileURI[string](writeFile(t, dir, "password", "first\n"))

		db := buildSpec(t, mysqlclient.ProviderParams{}, mysqlclient.Spec{
			Config:         cfg,
			ReloadInterval: time.Millisecond,
		})

		held, err := db.Conn(t.Context())
		require.NoError(t, err)

		defer held.Close()

		require.NoError(t, held.PingContext(t.Context()))

		exec(t, admin, "ALTER USER 'rotating'@'%' IDENTIFIED BY 'second'")
		writeFile(t, dir, "password", "second\n")

		// The held connection is busy, so each ping opens a new one, authenticating with the password read then.
		assert.Eventually(t, func() bool {
			return db.PingContext(t.Context()) == nil
		}, 5*time.Second, 10*time.Millisecond)

		_, err = held.ExecContext(t.Context(), "SELECT 1")
		require.NoError(t, err, "the connection opened before the rotation keeps working")
	})

	t.Run("no password", func(t *testing.T) {
		t.Parallel()

		admin := build(t, mysqlclient.ProviderParams{}, srv.config())
		exec(t, admin, "CREATE USER 'nopassword'@'%'")

		cfg := srv.config()
		cfg.User = "nopassword"
		cfg.Database = ""
		cfg.Password = configvalue.String{}

		require.NoError(t, build(t, mysqlclient.ProviderParams{}, cfg).PingContext(t.Context()))
	})

	t.Run("bad password", func(t *testing.T) {
		t.Parallel()

		cfg := srv.config()
		cfg.Password = configvalue.Literal("wr0ng-passw0rd")

		var got pools

		app := fx.New(
			fx.NopLogger,
			mysqlclient.Module,
			mysqlclient.ProvideClient("orders", func() mysqlclient.Spec { return mysqlclient.Spec{Config: cfg} }),
			fx.Populate(&got),
		)

		err := app.Start(t.Context())

		require.Error(t, err)
		assert.Contains(t, err.Error(), `"orders"`)
		assert.Contains(t, err.Error(), srv.host)
		assert.NotContains(t, err.Error(), "wr0ng-passw0rd")

		_ = got.Orders.Close()
	})

	t.Run("traced query", func(t *testing.T) {
		t.Parallel()

		rec := newTelemetryRecorder(t)
		db := build(t, mysqlclient.ProviderParams{TracerProvider: rec.tp}, srv.config())

		ctx, parent := rec.tp.Tracer("test").Start(t.Context(), "parent")

		var got string

		require.NoError(t, db.QueryRowContext(ctx, "SELECT CAST(? AS CHAR)", "s3cret-param").Scan(&got))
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

				if attr.Value.String() == "SELECT CAST(? AS CHAR)" {
					sawSQL = true
				}
			}
		}

		assert.True(t, sawSQL, "a span carries the SQL text")
	})

	t.Run("stop doesn't wait for a query in progress", func(t *testing.T) {
		t.Parallel()

		var got pools

		app := fx.New(fx.NopLogger, mysqlclient.Module, mysqlclient.ProvideClient("orders", srv.spec),
			fx.Populate(&got))
		require.NoError(t, app.Start(t.Context()))

		held, err := got.Orders.Conn(t.Context())
		require.NoError(t, err)

		// A query in progress holds the connection while stop runs.
		go func() { _, _ = held.ExecContext(t.Context(), "DO SLEEP(5)") }()

		time.Sleep(100 * time.Millisecond)

		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()

		start := time.Now()
		err = app.Stop(ctx)

		// database/sql's Close doesn't wait for a query in progress, so stop finishes inside the deadline.
		require.NoError(t, err)
		assert.Less(t, time.Since(start), time.Second, "a query in progress doesn't hang stop")
	})

	t.Run("arguments record no errors", func(t *testing.T) {
		t.Parallel()

		rec := newTelemetryRecorder(t)
		db := build(t, mysqlclient.ProviderParams{TracerProvider: rec.tp, MeterProvider: rec.mp}, srv.config())

		ctx, parent := rec.tp.Tracer("test").Start(t.Context(), "parent")
		_, err := db.ExecContext(ctx, "DO ?", 1)

		parent.End()
		require.NoError(t, err)

		for _, span := range rec.spans.Ended() {
			assert.NotEqual(t, codes.Error, span.Status().Code, "span %q", span.Name())
		}

		duration, found := rec.collect(t)["db.client.operation.duration"]
		require.True(t, found)

		histogram, isHistogram := duration.Data.(metricdata.Histogram[float64])
		require.True(t, isHistogram)

		for _, p := range histogram.DataPoints {
			_, failed := p.Attributes.Value("error.type")
			assert.False(t, failed, "a measurement with error status: %v", p.Attributes.ToSlice())
		}
	})

	t.Run("failed query records the code, not the message", func(t *testing.T) {
		t.Parallel()

		rec := newTelemetryRecorder(t)
		db := build(t, mysqlclient.ProviderParams{TracerProvider: rec.tp}, srv.config())

		exec(t, db, "CREATE TABLE users (email VARCHAR(255) NOT NULL UNIQUE)")
		exec(t, db, "INSERT INTO users (email) VALUES (?)", "alice@example.com")

		ctx, parent := rec.tp.Tracer("test").Start(t.Context(), "parent")
		_, err := db.ExecContext(ctx, "INSERT INTO users (email) VALUES (?)", "alice@example.com")

		parent.End()

		require.ErrorContains(t, err, "Duplicate entry")
		assertCodeNotMessage(t, rec.spans.Ended(), "alice@example.com", "1062")
	})

	t.Run("duplicate entry classifies", func(t *testing.T) {
		t.Parallel()

		var got pools

		app := fxtest.New(t,
			mysqlclient.Module,
			mysqlclient.ProvideClient("orders", srv.spec),
			fx.Populate(&got),
		)
		app.RequireStart()

		exec(t, got.Orders, "CREATE TABLE accounts (email VARCHAR(255) NOT NULL UNIQUE)")
		exec(t, got.Orders, "INSERT INTO accounts (email) VALUES (?)", "bob@example.com")

		_, err := got.Orders.ExecContext(t.Context(), "INSERT INTO accounts (email) VALUES (?)", "bob@example.com")

		app.RequireStop()

		require.Error(t, err)
		require.Contains(t, err.Error(), "bob@example.com", "the driver's error carries the value")

		err = mysqlfaults.From(err)

		require.ErrorIs(t, err, faults.ErrUniqueViolation)
		assert.NotContains(t, err.Error(), "bob@example.com")

		fault, isFault := errors.AsType[*mysqlfaults.Error](err)

		require.True(t, isFault)
		assert.Equal(t, "1062", fault.FaultCode())
	})

	t.Run("named client", func(t *testing.T) {
		t.Parallel()

		rec := newTelemetryRecorder(t)

		var got pools

		app := fxtest.New(t,
			mysqlclient.Module,
			fx.Supply(fx.Annotate(rec.mp, fx.As(new(metric.MeterProvider)))),
			mysqlclient.ProvideClient("orders", srv.spec),
			fx.Populate(&got),
		)
		app.RequireStart()

		held, err := got.Orders.Conn(t.Context())
		require.NoError(t, err)

		open := rec.collect(t)["db.sql.connection.open"]
		inUse := 0

		for _, p := range points(open, semconv.DBClientConnectionPoolName("orders")) {
			if status, found := p.Attributes.Value("status"); found && status.AsString() == "inuse" {
				inUse = int(p.Value)
			}
		}

		require.NoError(t, held.Close())
		assert.Equal(t, 1, inUse)

		app.RequireStop()

		require.Error(t, got.Orders.PingContext(t.Context()), "the pool is closed on stop")
		assert.NotContains(t, rec.collect(t), "db.sql.connection.open", "the pool metrics are unregistered on stop")
	})
}

func TestMySQLPoolRecoversFromAnUnansweredHandshake(t *testing.T) {
	t.Parallel()

	p := newProxy(t, startServer(t))

	spec := p.server.spec()
	spec.Config.Host, spec.Config.Port = "127.0.0.1", p.port
	spec.Config.Pool.MaxConns = 1
	spec.ConnectTimeout = 5 * time.Second

	db := buildSpec(t, mysqlclient.ProviderParams{}, spec)

	held, err := db.Conn(t.Context())
	require.NoError(t, err)

	// A query waits for the pool's only connection, so database/sql reopens the connection itself once it's lost, from
	// the one goroutine it has for that, with a context that never ends.
	waiting := make(chan error, 1)

	go func() { waiting <- db.PingContext(t.Context()) }()

	require.Eventually(t, func() bool { return db.Stats().WaitCount == 1 }, 10*time.Second, time.Millisecond)

	p.silent.Store(true)
	p.drop()
	require.Error(t, held.PingContext(t.Context()))
	_ = held.Close()

	require.Eventually(t, func() bool { return p.unanswered.Load() == 1 }, 10*time.Second, time.Millisecond)

	p.silent.Store(false)

	select {
	case err = <-waiting:
		require.ErrorIs(t, err, context.DeadlineExceeded, "the waiting query gets the failed attempt")
	case <-time.After(30 * time.Second):
		require.FailNow(t, "the unanswered attempt never ended")
	}

	require.NoError(t, db.PingContext(t.Context()), "the pool works again once the server answers")
}

func TestMySQLTLS(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	caPath, certPath, keyPath := newAuthority(t).issue(t, dir, "db.invalid")

	srv := startServer(t,
		testcontainers.WithFiles(
			testcontainers.ContainerFile{HostFilePath: caPath, ContainerFilePath: "/tls/ca.pem", FileMode: 0o644},
			testcontainers.ContainerFile{HostFilePath: certPath, ContainerFilePath: "/tls/server.crt", FileMode: 0o644},
			testcontainers.ContainerFile{HostFilePath: keyPath, ContainerFilePath: "/tls/server.key", FileMode: 0o644},
		),
		testcontainers.WithCmdArgs("--ssl-ca=/tls/ca.pem", "--ssl-cert=/tls/server.crt", "--ssl-key=/tls/server.key"),
	)

	for _, host := range []string{srv.host, "127.0.0.1"} {
		cfg := srv.config()
		cfg.Host = host
		cfg.TLS = tlsconfig.ClientConfig{Enabled: true, CA: fileURI[[]byte](caPath)}

		var name, cipher string

		require.NoError(t, build(t, mysqlclient.ProviderParams{}, cfg).
			QueryRowContext(t.Context(), "SHOW SESSION STATUS LIKE 'Ssl_cipher'").Scan(&name, &cipher), host)
		assert.NotEmpty(t, cipher, host)
	}

	cfg := srv.config()
	cfg.TLS = tlsconfig.ClientConfig{Enabled: true, CA: fileURI[[]byte](caPath)}

	assertVerifiesHosts(t, srv, cfg)
	assertReplacesLostConnections(t, srv, cfg)
}

func TestMySQLTimestampsOnANonUTCServer(t *testing.T) {
	t.Parallel()

	srv := startServer(t, testcontainers.WithCmdArgs("--default-time-zone=+05:00"))
	db := build(t, mysqlclient.ProviderParams{}, srv.config())

	exec(t, db, "CREATE TABLE events (at TIMESTAMP NOT NULL)")
	exec(t, db, "INSERT INTO events (at) VALUES (FROM_UNIXTIME(1765100000))")
	exec(t, db, "INSERT INTO events (at) VALUES (?)", time.Unix(1765200000, 0))

	rows, err := db.QueryContext(t.Context(), "SELECT at FROM events ORDER BY at")
	require.NoError(t, err)

	defer rows.Close()

	var got []time.Time

	for rows.Next() {
		var at time.Time

		require.NoError(t, rows.Scan(&at))

		got = append(got, at)
	}

	require.NoError(t, rows.Err())
	assert.Equal(t, []time.Time{time.Unix(1765100000, 0).UTC(), time.Unix(1765200000, 0).UTC()}, got)

	var zone string

	require.NoError(t, buildSpec(t, mysqlclient.ProviderParams{}, mysqlclient.Spec{
		Config: srv.config(),
		Params: map[string]string{"time_zone": "'+02:00'"},
	}).QueryRowContext(t.Context(), "SELECT @@session.time_zone").Scan(&zone))
	assert.Equal(t, "+02:00", zone, "Settings.Params' time_zone overrides the default")
}
