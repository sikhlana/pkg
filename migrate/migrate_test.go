package migrate_test

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"net"
	"sync/atomic"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"go.saifmahmud.name/pkg/migrate"
)

// The images the integration tests run, as the clients' own tests do.
const (
	postgresImage = "postgres:17-alpine"
	mysqlImage    = "mysql:8.4"
)

// scenario is a test of the suite, which runs on every database system.
type scenario func(t *testing.T, s testDB)

// serverScenario is a test only a database server can answer, which runs on each.
type serverScenario func(t *testing.T, s serverDB)

// suite returns the scenarios that apply files, by name. Their files use SQL every system accepts.
func suite() map[string]scenario {
	all := make(map[string]scenario)

	for _, part := range []map[string]scenario{
		migratorSuite(), instrumentSuite(), progressSuite(), versionsSuite(), targetSuite(), groupSuite(), runnerSuite(),
		startHookSuite(),
	} {
		maps.Copy(all, part)
	}

	return all
}

// serverSuite returns the scenarios that run on each server, by name.
func serverSuite() map[string]serverScenario {
	all := lockerSuite()
	all["versions of a database never migrated"] = testVersionsNeverMigrated
	all["no connection is left to a target"] = testNoConnectionLeft
	all["a start hook runs into the start limit"] = testStartHookLimit
	all["a start hook waits for the lock until the start limit"] = testStartHookLocked
	all["two apps start at once"] = testStartHooksAtOnce

	return all
}

// runSuite runs the suite's scenarios on s in parallel, each on databases of its own.
func runSuite(t *testing.T, s testDB) {
	t.Helper()

	for name, test := range suite() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			test(t, s)
		})
	}
}

// runServerSuite runs the suite's scenarios and the servers' own on s, as runSuite does.
func runServerSuite(t *testing.T, s serverDB) {
	t.Helper()

	runSuite(t, s.testDB)

	for name, test := range serverSuite() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			test(t, s)
		})
	}
}

func TestSQLite(t *testing.T) {
	t.Parallel()

	s := sqliteDB()

	runSuite(t, s)

	t.Run("versions of a database never migrated", func(t *testing.T) {
		t.Parallel()

		testVersionsWithoutTableLookup(t, s)
	})
}

func TestPostgres(t *testing.T) {
	t.Parallel()

	s := startPostgres(t)

	runServerSuite(t, s)

	t.Run("a failed file is rolled back", func(t *testing.T) {
		t.Parallel()

		testHalfFailedFile(t, s, "goose_db_version_app")
	})

	t.Run("an index built concurrently while a run waits", func(t *testing.T) {
		t.Parallel()

		testConcurrentIndex(t, s)
	})

	t.Run("goose's own session locker excludes a run", func(t *testing.T) {
		t.Parallel()

		testGooseSessionLocker(t, s)
	})

	t.Run("a file changes the session holding the lock", func(t *testing.T) {
		t.Parallel()

		testSessionChanged(t, s, plainPool, map[string]sessionFile{
			"to a failed transaction": {
				content: "-- +goose NO TRANSACTION\n" + up("BEGIN;", "INSERT INTO missing (id) VALUES (1);", "COMMIT;"),
				failed:  true,
			},
			"to another schema": {content: up("SET search_path TO pg_temp;", createTable("a")), failed: true},
		})
	})
}

func TestMySQL(t *testing.T) {
	t.Parallel()

	s := startMySQL(t)

	runServerSuite(t, s)

	t.Run("a failed file keeps its schema changes", func(t *testing.T) {
		t.Parallel()

		testHalfFailedFile(t, s, "first", "goose_db_version_app")
	})

	t.Run("a file changes the session holding the lock", func(t *testing.T) {
		t.Parallel()

		other := query[string](t, s.newDatabase(t).open(t), "SELECT DATABASE()")[0]
		open := func(t *testing.T, d database) *sql.DB {
			t.Helper()

			return d.open(t)
		}

		testSessionChanged(t, s, open, map[string]sessionFile{
			// goose then looks for its version table in the other database, so the run fails.
			"to another database": {content: up("USE "+other+";", createTable("a")), failed: true},
			"to hold a lock":      {content: up("SELECT GET_LOCK('its-own', 0);", createTable("a"))},
		})
	})
}

// startPostgres starts a Postgres container, skipping under -short, and ends it with the test.
func startPostgres(t *testing.T) serverDB {
	t.Helper()

	if testing.Short() {
		t.Skip("starts a Postgres container")
	}

	ctr, err := tcpostgres.Run(t.Context(), postgresImage,
		tcpostgres.WithUsername("app"),
		tcpostgres.WithPassword("apppass"),
		tcpostgres.WithDatabase("admin"),
		tcpostgres.BasicWaitStrategies(),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	addr := address(t, ctr, "5432/tcp")

	// A pool is wrapped as an app wraps postgresclient's.
	connect := func(t *testing.T, name string, h *hooks) (*sql.DB, func()) {
		t.Helper()

		pool, poolErr := pgxpool.New(t.Context(), "postgres://app:apppass@"+addr+"/"+name)
		require.NoError(t, poolErr)

		if h == nil {
			return stdlib.OpenDBFromPool(pool), pool.Close
		}

		db := sql.OpenDB(h.wrap(stdlib.GetPoolConnector(pool)))
		db.SetMaxIdleConns(0)

		return db, pool.Close
	}

	return serverDB{
		dialect: migrate.Postgres,
		create:  createOn(t, connect),
		tables:  "SELECT tablename FROM pg_tables WHERE schemaname = current_schema()",
		isDriverError: func(err error) bool {
			_, ok := errors.AsType[*pgconn.PgError](err)

			return ok
		},
		builtin: migrate.PostgresLocker,
		session: "SELECT pg_backend_pid()",
		others: "SELECT pid FROM pg_stat_activity " +
			"WHERE datname = current_database() AND pid <> pg_backend_pid()",
		kill:  "SELECT pg_terminate_backend(%d)",
		sleep: "SELECT pg_sleep(60);",
	}
}

// startMySQL starts a MySQL container, skipping under -short, and ends it with the test.
func startMySQL(t *testing.T) serverDB {
	t.Helper()

	if testing.Short() {
		t.Skip("starts a MySQL container")
	}

	ctr, err := tcmysql.Run(t.Context(), mysqlImage,
		tcmysql.WithUsername("root"),
		tcmysql.WithPassword("rootpass"),
		tcmysql.WithDatabase("admin"),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	addr := address(t, ctr, "3306/tcp")

	connect := func(t *testing.T, name string, h *hooks) (*sql.DB, func()) {
		t.Helper()

		cfg := mysql.NewConfig()
		cfg.User, cfg.Passwd, cfg.Net, cfg.Addr, cfg.DBName = "root", "rootpass", "tcp", addr, name
		cfg.Logger = &mysql.NopLogger{}

		connector, connectorErr := mysql.NewConnector(cfg)
		require.NoError(t, connectorErr)

		return sql.OpenDB(h.wrap(connector)), nil
	}

	return serverDB{
		dialect: migrate.MySQL,
		create:  createOn(t, connect),
		tables:  "SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE()",
		isDriverError: func(err error) bool {
			_, ok := errors.AsType[*mysql.MySQLError](err)

			return ok
		},
		builtin: migrate.MySQLLocker,
		session: "SELECT CONNECTION_ID()",
		others: "SELECT id FROM information_schema.processlist " +
			"WHERE db = DATABASE() AND id <> CONNECTION_ID()",
		kill:  "KILL %d",
		sleep: "SELECT SLEEP(60);",
	}
}

// address returns the host and port the container serves port on.
func address(t *testing.T, ctr testcontainers.Container, port string) string {
	t.Helper()

	host, err := ctr.Host(t.Context())
	require.NoError(t, err)

	mapped, err := ctr.MappedPort(t.Context(), port)
	require.NoError(t, err)

	return net.JoinHostPort(host, mapped.Port())
}

// createOn returns a testDB's create for a server on which connect opens pools: each database is a new one, made through
// a pool on the database admin.
func createOn(
	t *testing.T,
	connect func(t *testing.T, name string, h *hooks) (*sql.DB, func()),
) func(t *testing.T) connectFunc {
	t.Helper()

	var created atomic.Int64

	on := func(name string) connectFunc {
		return func(t *testing.T, h *hooks) (*sql.DB, func()) {
			t.Helper()

			return connect(t, name, h)
		}
	}
	admin := database{connect: on("admin")}.open(t)

	return func(t *testing.T) connectFunc {
		t.Helper()

		name := fmt.Sprintf("test%d", created.Add(1))
		exec(t, admin, "CREATE DATABASE "+name)

		return on(name)
	}
}

// testHalfFailedFile runs a file whose second statement fails, and expects the database to be left with tables.
func testHalfFailedFile(t *testing.T, s serverDB, tables ...string) {
	t.Helper()

	d := s.newDatabase(t)
	set := s.set("app", map[string]string{"1_a.sql": up(createTable("first"), "INSERT INTO missing (id) VALUES (1);")})

	_, err := s.migrator(t, migrate.Params{}).Up(t.Context(), d.open(t), set)

	require.Error(t, err)
	require.Equal(t, tables, d.tableNames(t))
	require.Empty(t, d.recorded(t, "goose_db_version_app"))
}
