package migrate_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io/fs"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	goosedb "github.com/pressly/goose/v3/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/migrate"
)

// migratorSuite is the scenarios of Migrator.Up.
func migratorSuite() map[string]scenario {
	return map[string]scenario{
		"a new database gets every file":                  testNewDatabase,
		"only pending files run":                          testOnlyPendingFiles,
		"nothing pending":                                 testNothingPending,
		"a library's embedded files":                      testEmbeddedFiles,
		"a folder on disk":                                testFolder,
		"a folder mounted from a ConfigMap":               testConfigMap,
		"a library adds an older-dated file":              testOlderFileOfAnotherSet,
		"two sets use one version":                        testTwoSetsUseOneVersion,
		"a database goose already migrates carries on":    testTakingOverGoose,
		"a file that doesn't parse":                       testMalformedFile,
		"an older file arrives late":                      testOutOfOrder,
		"a failed file":                                   testFailedFile,
		"a run cut off after its last file":               testCutOffAfterLastFile,
		"a run cut off during a file":                     testCutOffDuringFile,
		"a run cut off as it creates its version table":   testCutOffCreatingVersionTable,
		"a file leaves its own transaction open":          testForgottenCommit,
		"a file fails after one left a transaction open":  testFailureAfterForgottenCommit,
		"a file fails inside its own transaction":         testFailureInOwnTransaction,
		"the connection is lost after the last file":      testConnectionLostAfterLastFile,
		"the applied versions can't be read back":         testVersionsNotReadBack,
		"a transaction is ended only after a file":        testRollbackOnlyAfterAFile,
		"the lock wait runs out":                          testLockWaitRunsOut,
		"a Go migration in goose's registry doesn't run":  testGlobalGoMigration,
		"a database migrated by newer code is left alone": testDatabaseAhead,
	}
}

func testNewDatabase(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	set := s.set("app", map[string]string{"10_c.sql": table("c"), "1_a.sql": table("a"), "2_b.sql": table("b")})

	res := s.up(t, d.open(t), set)

	assert.Equal(t, []int64{1, 2, 10}, res.Applied)
	assert.Equal(t, []int64{1, 2, 10}, d.recorded(t, "goose_db_version_app"))
	assert.Equal(t, []string{"a", "b", "c", "goose_db_version_app"}, d.tableNames(t))
}

func testOnlyPendingFiles(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	db := d.open(t)
	contents := map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b"), "3_c.sql": table("c")}

	s.up(t, db, s.set("app", contents))

	contents["4_d.sql"] = table("d")

	assert.Equal(t, []int64{4}, s.up(t, db, s.set("app", contents)).Applied)
	assert.Equal(t, []int64{1, 2, 3, 4}, d.recorded(t, "goose_db_version_app"))
}

func testNothingPending(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	db := d.open(t)
	set := s.set("app", map[string]string{"1_a.sql": table("a")})

	s.up(t, db, set)

	assert.Empty(t, s.up(t, db, set).Applied)
	assert.Equal(t, []int64{1}, d.recorded(t, "goose_db_version_app"))
}

func testEmbeddedFiles(t *testing.T, s testDB) {
	d := s.newDatabase(t)

	res := s.up(t, d.open(t), migrate.Set{Name: "outbox", Dialect: s.dialect, Files: outboxMigrations})

	assert.Equal(t, []int64{1}, res.Applied)
	assert.Equal(t, []string{"goose_db_version_outbox", "outbox"}, d.tableNames(t))
}

func testFolder(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	db := d.open(t)
	dir := t.TempDir()
	set := migrate.Set{Name: "app", Dialect: s.dialect, Files: folder(dir)}

	writeFile(t, dir, "1_a.sql", table("a"))
	assert.Equal(t, []int64{1}, s.up(t, db, set).Applied)

	writeFile(t, dir, "2_b.sql", table("b"))
	assert.Equal(t, []int64{2}, s.up(t, db, set).Applied, "a run reads the folder as it is when it starts")
}

func testConfigMap(t *testing.T, s testDB) {
	dir := t.TempDir()
	configMap(t, dir, map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b")})

	res := s.up(t, s.newDatabase(t).open(t), migrate.Set{Name: "app", Dialect: s.dialect, Files: folder(dir)})

	assert.Equal(t, []int64{1, 2}, res.Applied)
}

func testOlderFileOfAnotherSet(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	db := d.open(t)
	library := map[string]string{"20260101000000_outbox.sql": table("outbox")}

	s.up(t, db, s.set("outbox", library))
	s.up(t, db, s.set("app", map[string]string{"20260601000000_orders.sql": table("orders")}))

	library["20260301000000_dead.sql"] = table("dead")

	assert.Equal(t, []int64{20260301000000}, s.up(t, db, s.set("outbox", library)).Applied)
	assert.Equal(t, []int64{20260601000000}, d.recorded(t, "goose_db_version_app"))
}

func testTwoSetsUseOneVersion(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	db := d.open(t)

	assert.Equal(t, []int64{1}, s.up(t, db, s.set("my-lib", map[string]string{"1_a.sql": table("a")})).Applied)
	assert.Equal(t, []int64{1}, s.up(t, db, s.set("app", map[string]string{"1_b.sql": table("b")})).Applied)
	assert.Equal(t, []string{"a", "b", "goose_db_version_app", "goose_db_version_my_lib"}, d.tableNames(t))
}

func testTakingOverGoose(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	db := d.open(t)
	contents := map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b"), "3_c.sql": table("c")}

	fsys, err := files(contents)()
	require.NoError(t, err)

	provider, err := goose.NewProvider(goosedb.Dialect(s.dialect), db, fsys, goose.WithDisableGlobalRegistry(true))
	require.NoError(t, err)

	_, err = provider.Up(t.Context())
	require.NoError(t, err)

	contents["4_d.sql"] = table("d")
	set := s.set("app", contents)
	set.Table = migrate.DefaultTable

	assert.Equal(t, []int64{4}, s.up(t, db, set).Applied)
	assert.Equal(t, []int64{1, 2, 3, 4}, d.recorded(t, "goose_db_version"))
}

// goose parses every pending file before it applies the first, which the module relies on.
func testMalformedFile(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	set := s.set("app", map[string]string{"1_a.sql": table("a"), "2_b.sql": createTable("b")})

	res, err := s.migrator(t, migrate.Params{}).Up(t.Context(), d.open(t), set)

	require.ErrorContains(t, err, "2_b.sql")
	require.ErrorContains(t, err, `"app"`)
	assert.Empty(t, res.Applied)
	assert.Equal(t, []string{"goose_db_version_app"}, d.tableNames(t))
}

func testOutOfOrder(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	db := d.open(t)
	contents := map[string]string{"1_a.sql": table("a"), "3_c.sql": table("c")}

	s.up(t, db, s.set("app", contents))

	contents["2_b.sql"] = table("b")
	contents["4_d.sql"] = table("d")

	res, err := s.migrator(t, migrate.Params{}).Up(t.Context(), db, s.set("app", contents))

	require.ErrorContains(t, err, "version 2")
	require.ErrorContains(t, err, `"app"`)
	assert.Empty(t, res.Applied)
	assert.Equal(t, []int64{1, 3}, d.recorded(t, "goose_db_version_app"))
	assert.NotContains(t, d.tableNames(t), "d")
}

func testFailedFile(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	db := d.open(t)
	contents := map[string]string{
		"1_a.sql": table("a"),
		"2_b.sql": table("b"),
		"3_c.sql": up("INSERT INTO missing (id) VALUES (1);"),
		"4_d.sql": table("d"),
	}

	res, err := s.migrator(t, migrate.Params{}).Up(t.Context(), db, s.set("app", contents))

	assert.Equal(t, []int64{1, 2}, res.Applied)

	failure, ok := errors.AsType[*migrate.MigrationError](err)
	require.True(t, ok)
	assert.Equal(t, "app", failure.Set)
	assert.Equal(t, int64(3), failure.Version)
	assert.Equal(t, "3_c.sql", failure.File)
	assert.True(t, s.isDriverError(err), "the database's own error is still found")
	require.ErrorContains(t, err, `"app"`)
	require.ErrorContains(t, err, "3_c.sql")

	assert.Equal(t, []int64{1, 2}, d.recorded(t, "goose_db_version_app"))
	assert.NotContains(t, d.tableNames(t), "d")

	contents["3_c.sql"] = table("c")

	assert.Equal(t, []int64{3, 4}, s.up(t, db, s.set("app", contents)).Applied, "it goes on from the fixed file")
}

// goose reports no results when it fails after the last file, so the module counts the files it saw complete, whatever
// the app's logger accepts.
func testCutOffAfterLastFile(t *testing.T, s testDB) {
	info, infoLog := newLog(slog.LevelInfo)
	warn, warnLog := newLog(slog.LevelWarn)
	unused := &logBuffer{}

	for name, test := range map[string]struct {
		logger *slog.Logger
		log    *logBuffer
	}{"info": {info, infoLog}, "warn": {warn, warnLog}, "no logger": {nil, unused}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			last := false
			d := s.newDatabase(t)
			db := d.openHooked(t, &hooks{
				beforeExec: func(stmt string) error {
					last = last || strings.Contains(stmt, "TABLE b ")

					return nil
				},
				afterCommit: func() {
					if last {
						cancel()
					}
				},
			})
			rec := newTelemetry(t)
			set := s.set("app", map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b")})

			res, err := s.migrator(t, rec.params(test.logger)).Up(ctx, db, set)

			require.ErrorIs(t, err, context.Canceled)
			assert.NotContains(
				t,
				test.log.String(),
				"unconfirmed",
				"the versions are read back though the context has ended",
			)
			assert.Equal(t, []int64{1, 2}, res.Applied)
			assert.Equal(t, []int64{1, 2}, d.recorded(t, "goose_db_version_app"))
			assert.Equal(t, map[string]int64{"app": 2}, rec.filesApplied(t))
		})
	}
}

// A driver can report only the connection the context's end closed, so one variant does.
func testCutOffDuringFile(t *testing.T, s testDB) {
	for name, driverErr := range map[string]error{"driver's own error": nil, "lost connection": driver.ErrBadConn} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			d := s.newDatabase(t)
			db := d.openHooked(t, &hooks{beforeExec: func(stmt string) error {
				if !strings.Contains(stmt, "TABLE b ") {
					return nil
				}

				cancel()

				return driverErr
			}})
			set := s.set("app", map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b"), "3_c.sql": table("c")})

			res, err := s.migrator(t, migrate.Params{}).Up(ctx, db, set)

			require.ErrorIs(t, err, context.Canceled)
			assert.Equal(t, []int64{1}, res.Applied)
			assert.Equal(t, []int64{1}, d.recorded(t, "goose_db_version_app"))

			failure, ok := errors.AsType[*migrate.MigrationError](err)
			require.True(t, ok)
			assert.Equal(t, int64(2), failure.Version)
		})
	}
}

// MySQL commits the version table before its first row is there, so an interrupted first run leaves it empty.
func testCutOffCreatingVersionTable(t *testing.T, s testDB) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	d := s.newDatabase(t)
	db := d.openHooked(t, &hooks{beforeExec: func(stmt string) error {
		if strings.Contains(stmt, "INSERT INTO goose_db_version_app") {
			cancel()
		}

		return nil
	}})
	set := s.set("app", map[string]string{"1_a.sql": table("a")})

	res, err := s.migrator(t, migrate.Params{}).Up(ctx, db, set)

	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, res.Applied)

	assert.Equal(t, []int64{1}, s.up(t, d.open(t), set).Applied, "the next run carries on")
}

// goose records a file's version inside whatever transaction the file left open.
func testForgottenCommit(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	db := d.open(t)
	rec := newTelemetry(t)
	contents := map[string]string{
		"1_a.sql": table("a"),
		"2_b.sql": ownTransaction("BEGIN;", "INSERT INTO a (id) VALUES (1);"),
	}

	res, err := s.migrator(t, rec.params(nil)).Up(t.Context(), db, s.set("app", contents))

	require.ErrorIs(t, err, migrate.ErrNotCommitted)

	failure, ok := errors.AsType[*migrate.MigrationError](err)
	require.True(t, ok)
	assert.Equal(
		t,
		&migrate.MigrationError{Set: "app", File: "2_b.sql", Version: 2, Err: migrate.ErrNotCommitted},
		failure,
	)
	assert.Equal(t, []int64{1}, res.Applied)
	assert.Equal(t, map[string]int64{"app": 1}, rec.filesApplied(t))
	assert.Equal(t, map[string]uint64{"app failed": 1}, rec.runs(t))
	assert.Equal(t, []int64{1}, d.recorded(t, "goose_db_version_app"))
	assert.Empty(t, query[int64](t, d.open(t), "SELECT id FROM a"))

	contents["2_b.sql"] = ownTransaction("BEGIN;", "INSERT INTO a (id) VALUES (1);", "COMMIT;")

	assert.Equal(t, []int64{2}, s.up(t, db, s.set("app", contents)).Applied)
	assert.Equal(t, []int64{1}, query[int64](t, d.open(t), "SELECT id FROM a"))
}

func testFailureAfterForgottenCommit(t *testing.T, s testDB) {
	d := s.newDatabase(t)

	res, err := s.migrator(t, migrate.Params{}).Up(t.Context(), d.open(t), s.set("app", map[string]string{
		"1_a.sql": table("a"),
		"2_b.sql": ownTransaction("BEGIN;", "INSERT INTO a (id) VALUES (1);"),
		"3_c.sql": ownTransaction("INSERT INTO missing (id) VALUES (1);"),
	}))

	require.ErrorIs(t, err, migrate.ErrNotCommitted)

	failure, ok := errors.AsType[*migrate.MigrationError](err)
	require.True(t, ok)
	assert.Equal(t, int64(2), failure.Version, "the first file the database doesn't have")
	assert.True(t, s.isDriverError(err), "the later file's failure is reported too")
	require.ErrorContains(t, err, "3_c.sql")
	assert.Equal(t, []int64{1}, res.Applied)
	assert.Equal(t, []int64{1}, d.recorded(t, "goose_db_version_app"))
}

// The connection goes back to the app's pool, where a transaction left open would swallow the app's next writes.
func testFailureInOwnTransaction(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	db := d.open(t)

	res, err := s.migrator(t, migrate.Params{}).Up(t.Context(), db, s.set("app", map[string]string{
		"1_a.sql": table("a"),
		"2_b.sql": ownTransaction(
			"BEGIN;", "INSERT INTO a (id) VALUES (1);", "INSERT INTO a (id) VALUES (1);", "COMMIT;"),
	}))

	require.Error(t, err)
	require.NotErrorIs(t, err, migrate.ErrNotCommitted)
	assert.Equal(t, []int64{1}, res.Applied)

	exec(t, db, "INSERT INTO a (id) VALUES (99)")

	assert.Equal(
		t,
		[]int64{99},
		query[int64](t, d.open(t), "SELECT id FROM a"),
		"another connection sees the write alone",
	)
}

// goose fails a finished run when it closes a connection it finds closed already.
func testConnectionLostAfterLastFile(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	db := d.openHooked(t, &hooks{beforeExec: func(stmt string) error {
		if stmt == "ROLLBACK" {
			return driver.ErrBadConn
		}

		return nil
	}})

	res, err := s.migrator(t, migrate.Params{}).Up(t.Context(), db,
		s.set("app", map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b")}))

	require.NoError(t, err)
	assert.Equal(t, []int64{1, 2}, res.Applied)
	assert.Equal(t, []int64{1, 2}, d.recorded(t, "goose_db_version_app"))
}

func testVersionsNotReadBack(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	logger, log := newLog(slog.LevelWarn)
	ended := false

	db := d.openHooked(t, &hooks{
		beforeExec: func(stmt string) error {
			ended = ended || stmt == "ROLLBACK"

			return nil
		},
		beforeQuery: func(stmt string) error {
			if ended && strings.Contains(stmt, "goose_db_version_app") {
				return errors.New("no route to host")
			}

			return nil
		},
	})

	res, err := s.migrator(t, migrate.Params{Logger: logger}).
		Up(t.Context(), db, s.set("app", map[string]string{"1_a.sql": table("a")}))

	require.NoError(t, err)
	assert.Equal(t, []int64{1}, res.Applied)

	records := log.records(t)

	require.Len(t, records, 1)
	assert.Equal(t, "WARN", records[0]["level"])
	assert.Equal(t, "app", records[0]["set"])
	assert.Contains(t, records[0]["error"], "no route to host")
}

// Postgres logs a warning on the server for a ROLLBACK with no transaction to end, so a run sends no needless one.
func testRollbackOnlyAfterAFile(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	rollbacks := 0
	db := d.openHooked(t, &hooks{beforeExec: func(stmt string) error {
		if stmt == "ROLLBACK" {
			rollbacks++
		}

		return nil
	}})
	m := s.migrator(t, migrate.Params{})

	_, err := m.Up(t.Context(), db, s.set("app", map[string]string{"1_a.sql": "CREATE TABLE a (id INTEGER);"}))
	require.Error(t, err)
	assert.Zero(t, rollbacks, "a file that doesn't parse, on a database whose version table is created first")

	set := s.set("app", map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b")})

	s.up(t, db, set)
	assert.Equal(t, 1, rollbacks)

	s.up(t, db, set)
	assert.Equal(t, 1, rollbacks, "nothing pending")
}

func testLockWaitRunsOut(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	m := newMigrator(t, migrate.Settings{
		LockWait: time.Millisecond,
		Lockers:  lockers(s.dialect, &scriptedLocker{freeAt: time.Now().Add(time.Hour)}),
	}, migrate.Params{})

	res, err := m.Up(t.Context(), d.open(t), s.set("app", map[string]string{"1_a.sql": table("a")}))

	require.ErrorIs(t, err, migrate.ErrLockWait)
	require.ErrorContains(t, err, `"app"`)
	assert.Empty(t, res.Applied)
	assert.NotContains(t, d.tableNames(t), "a")
}

// registerGoMigration puts a Go migration in goose's global registry, as a package that registers one in its init does.
var registerGoMigration = sync.OnceFunc(func() {
	goose.AddNamedMigrationContext("2_global.go",
		func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, createTable("global"))

			return err
		},
		nil,
	)
})

func testGlobalGoMigration(t *testing.T, s testDB) {
	registerGoMigration()

	d := s.newDatabase(t)

	assert.Equal(t, []int64{1}, s.up(t, d.open(t), s.set("app", map[string]string{"1_a.sql": table("a")})).Applied)
	assert.NotContains(t, d.tableNames(t), "global")
}

func testDatabaseAhead(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	db := d.open(t)

	s.up(t, db, s.set("app", map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b")}))

	assert.Empty(t, s.up(t, db, s.set("app", map[string]string{"1_a.sql": table("a")})).Applied)
	assert.Equal(t, []int64{1, 2}, d.recorded(t, "goose_db_version_app"))
}

func TestUpRefusesASetBeforeUsingTheDatabase(t *testing.T) {
	t.Parallel()

	unversioned := set("app")
	unversioned.Files = named("add_orders.sql")

	unlocked := set("app")
	unlocked.Dialect = migrate.SQLite

	broken := set("app")
	broken.Files = func() (fs.FS, error) { return nil, fs.ErrPermission }

	tests := map[string]struct {
		set  migrate.Set
		want error
		text string
	}{
		"a bad file":               {set: unversioned, want: migrate.ErrInvalidFile, text: "add_orders.sql"},
		"files that can't open":    {set: broken, want: fs.ErrPermission, text: `"app"`},
		"a dialect without a lock": {set: unlocked, want: migrate.ErrNoLocker, text: "sqlite3"},
		"a dialect goose can't use": {
			set:  migrate.Set{Name: "app", Files: named("1_a.sql")},
			want: migrate.ErrUnknownDialect,
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			db, used := unusedDB(t)

			_, err := newMigrator(t, migrate.Settings{}, migrate.Params{}).Up(t.Context(), db, test.set)

			require.ErrorIs(t, err, test.want)
			require.ErrorContains(t, err, test.text)
			assert.False(t, used.Load())
		})
	}
}

func TestUpReturnsTheErrorOfAnUnreachableDatabase(t *testing.T) {
	t.Parallel()

	db, _ := unusedDB(t)

	_, err := newMigrator(t, migrate.Settings{}, migrate.Params{}).Up(t.Context(), db, set("app"))

	require.ErrorContains(t, err, "this database isn't to be used")
	require.NotErrorIs(t, err, migrate.ErrLockWait)
}

func TestNewRefusesANegativeLockWait(t *testing.T) {
	t.Parallel()

	_, err := migrate.New(migrate.Settings{LockWait: -time.Second}, migrate.Params{})

	require.ErrorContains(t, err, "Settings.LockWait")
}

func TestModule(t *testing.T) {
	t.Parallel()

	s := sqliteDB()

	for name, settings := range map[string]fx.Option{
		"supplied": migrate.WithSettings(migrate.Settings{Lockers: s.lockers}),
		"built": fx.Provide(migrate.AsSettings(func() migrate.Settings {
			return migrate.Settings{Lockers: s.lockers}
		})),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var m *migrate.Migrator

			logger, log := newLog(slog.LevelInfo)

			fxtest.New(t, fx.NopLogger, migrate.Module, settings, fx.Supply(logger), fx.Populate(&m)).
				RequireStart().RequireStop()

			_, err := m.Up(
				t.Context(),
				s.newDatabase(t).open(t),
				s.set("app", map[string]string{"1_a.sql": table("a")}),
			)

			require.NoError(t, err)
			assert.NotEmpty(t, log.records(t))
		})
	}
}

func TestModuleRefusesANegativeLockWait(t *testing.T) {
	t.Parallel()

	app := fx.New(fx.NopLogger, migrate.Module, migrate.WithSettings(migrate.Settings{LockWait: -1}),
		fx.Invoke(func(*migrate.Migrator) {}))

	assert.ErrorContains(t, app.Err(), "Settings.LockWait")
}
