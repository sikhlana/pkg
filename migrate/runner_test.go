package migrate_test

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/migrate"
)

// runnerSuite is the scenarios of the migrate command.
func runnerSuite() map[string]scenario {
	return map[string]scenario{
		"the command migrates every database":                testCommand,
		"the command goes on past a failed database":         testCommandDatabaseFails,
		"the command stops at a failed set":                  testCommandSetFails,
		"the command is stopped during a file":               testCommandStoppedDuringFile,
		"the command is stopped between databases":           testCommandStoppedBetweenDatabases,
		"the command is stopped between sets":                testCommandStoppedBetweenSets,
		"the command reads a folder its config names":        testCommandFolderFromConfig,
		"a command without the runner migrates nothing":      testServingCommand,
		"the command says a database was already up to date": testCommandUpToDate,
	}
}

// fileLines returns the records log holds about a file, each as its message, database, set and file.
func fileLines(t *testing.T, log *logBuffer) []string {
	t.Helper()

	var got []string

	for _, record := range log.records(t) {
		if record["file"] != nil {
			got = append(
				got,
				fmt.Sprint(record["msg"], ": ", record["database"], " ", record["set"], " ", record["file"]),
			)
		}
	}

	return got
}

// runCommand runs a command listing migrate's Module and runner and opts, and returns its error and what it logged.
func (s testDB) runCommand(ctx context.Context, opts ...fx.Option) (*logBuffer, error) {
	logger, log := newLog(slog.LevelInfo)

	err := kernelrun.Run(ctx, kernelrun.Options{},
		fx.NopLogger,
		migrate.Module,
		migrate.WithSettings(migrate.Settings{Lockers: s.lockers}),
		migrate.ProvideRunner(),
		fx.Supply(logger),
		fx.Options(opts...),
	)

	return log, err
}

// provide adds the database name, db taking sets.
func provide(name string, db *sql.DB, sets ...migrate.Set) fx.Option {
	return migrate.ProvideDatabase(name, func() migrate.Spec { return migrate.Spec{DB: db, Sets: sets} })
}

func testCommand(t *testing.T, s testDB) {
	main, audit := s.newDatabase(t), s.newDatabase(t)

	log, err := s.runCommand(t.Context(),
		provide("main", main.open(t),
			s.set("outbox", map[string]string{"1_outbox.sql": table("outbox")}),
			s.set("app", map[string]string{"1_orders.sql": table("orders")}),
		),
		provide("audit", audit.open(t), s.set("audit", map[string]string{"1_audit.sql": table("audit")})),
	)

	require.NoError(t, err)
	assert.Equal(t, []string{
		"applying migration: audit audit 1_audit.sql",
		"migration applied: audit audit 1_audit.sql",
		"applying migration: main outbox 1_outbox.sql",
		"migration applied: main outbox 1_outbox.sql",
		"applying migration: main app 1_orders.sql",
		"migration applied: main app 1_orders.sql",
	}, fileLines(t, log))
	assert.Equal(t, []string{"goose_db_version_app", "goose_db_version_outbox", "orders", "outbox"}, main.tableNames(t))
	assert.Equal(t, []string{"audit", "goose_db_version_audit"}, audit.tableNames(t))
}

func testCommandDatabaseFails(t *testing.T, s testDB) {
	main, audit := s.newDatabase(t), s.newDatabase(t)

	_, err := s.runCommand(t.Context(),
		provide("main", main.open(t), s.set("app", map[string]string{"1_a.sql": table("a")})),
		provide("audit", audit.open(t), s.set("audit", map[string]string{"1_b.sql": up("DROP TABLE missing;")})),
	)

	require.ErrorContains(t, err, `database "audit"`)
	assert.NotContains(t, err.Error(), `"main"`)
	assert.True(t, s.isDriverError(err))
	assert.Contains(t, main.tableNames(t), "a")
}

func testCommandSetFails(t *testing.T, s testDB) {
	d := s.newDatabase(t)

	log, err := s.runCommand(t.Context(), provide("main", d.open(t),
		s.set("outbox", map[string]string{"1_a.sql": up("DROP TABLE missing;")}),
		s.set("app", map[string]string{"1_b.sql": table("b")}),
	))

	require.ErrorContains(t, err, `"outbox"`)
	assert.Equal(t, []string{"applying migration: main outbox 1_a.sql"}, fileLines(t, log))
	assert.NotContains(t, d.tableNames(t), "b")
}

func testCommandStoppedDuringFile(t *testing.T, s testDB) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	main, audit := s.newDatabase(t), s.newDatabase(t)
	auditDB := audit.openHooked(t, &hooks{beforeExec: func(stmt string) error {
		if strings.Contains(stmt, "TABLE a ") {
			cancel()
		}

		return nil
	}})

	log, err := s.runCommand(ctx,
		provide("audit", auditDB, s.set("audit", map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b")})),
		provide("main", main.open(t), s.set("app", map[string]string{"1_c.sql": table("c")})),
	)

	require.ErrorIs(t, err, kernelrun.ErrInterrupted)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, `database "audit"`)
	require.ErrorContains(t, err, "not migrated: main")
	assert.Equal(t, []string{"applying migration: audit audit 1_a.sql"}, fileLines(t, log))
	assert.Empty(t, main.tableNames(t))
}

// stopAfter returns a pool on d, and lockers for a Settings, that call stop once the run creating the table name has
// released its lock, as it ends.
func (s testDB) stopAfter(
	t *testing.T,
	d database,
	name string,
	stop func(),
) (*sql.DB, map[migrate.Dialect]migrate.Locker) {
	t.Helper()

	locker, err := migrate.SettingsLocker(migrate.Settings{Lockers: s.lockers}, s.dialect)
	require.NoError(t, err)

	last := false
	db := d.openHooked(t, &hooks{beforeExec: func(stmt string) error {
		last = last || strings.Contains(stmt, "TABLE "+name+" ")

		return nil
	}})

	return db, lockers(s.dialect, &unlockHook{Locker: locker, after: func() {
		if last {
			stop()
		}
	}})
}

// unlockHook is a Locker that calls after once it has released its lock.
type unlockHook struct {
	migrate.Locker

	after func()
}

// Unlock releases the lock, then calls after.
func (l *unlockHook) Unlock(ctx context.Context, conn *sql.Conn) error {
	defer l.after()

	return l.Locker.Unlock(ctx, conn)
}

func testCommandStoppedBetweenDatabases(t *testing.T, s testDB) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	main, audit := s.newDatabase(t), s.newDatabase(t)
	auditDB, stopping := s.stopAfter(t, audit, "a", cancel)
	s.lockers = stopping

	_, err := s.runCommand(ctx,
		provide("audit", auditDB, s.set("audit", map[string]string{"1_a.sql": table("a")})),
		provide("main", main.open(t), s.set("app", map[string]string{"1_b.sql": table("b")})),
	)

	require.ErrorIs(t, err, kernelrun.ErrInterrupted)
	require.ErrorContains(t, err, "not migrated: main")
	assert.NotContains(t, err.Error(), "audit")
	assert.Equal(t, []int64{1}, audit.recorded(t, "goose_db_version_audit"))
	assert.Empty(t, main.tableNames(t))
}

func testCommandStoppedBetweenSets(t *testing.T, s testDB) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	d := s.newDatabase(t)
	db, stopping := s.stopAfter(t, d, "a", cancel)
	s.lockers = stopping

	_, err := s.runCommand(ctx, provide("main", db,
		s.set("outbox", map[string]string{"1_a.sql": table("a")}),
		s.set("app", map[string]string{"1_b.sql": table("b")}),
	))

	require.ErrorIs(t, err, kernelrun.ErrInterrupted)
	require.ErrorContains(t, err, `database "main": set "app" not run`)
	assert.Equal(t, []string{"a", "goose_db_version_outbox"}, d.tableNames(t))
}

// appConfig is an app's operator config naming a folder of migrations.
type appConfig struct {
	Migrations string
}

func testCommandFolderFromConfig(t *testing.T, s testDB) {
	dir := filepath.Join(t.TempDir(), "migrations")
	require.NoError(t, os.Mkdir(dir, 0o700))
	writeFile(t, dir, "1_a.sql", table("a"))

	d := s.newDatabase(t)
	db := d.open(t)

	_, err := s.runCommand(t.Context(),
		fx.Supply(appConfig{Migrations: dir}),
		migrate.ProvideDatabase("main", func(c appConfig) migrate.Spec {
			return migrate.Spec{DB: db, Sets: []migrate.Set{
				{Name: "app", Dialect: s.dialect, Files: folder(c.Migrations)},
			}}
		}),
	)

	require.NoError(t, err)
	assert.Equal(t, []int64{1}, d.recorded(t, "goose_db_version_app"))
}

func testCommandUpToDate(t *testing.T, s testDB) {
	db := s.newDatabase(t).open(t)
	set := s.set("app", map[string]string{"4_d.sql": table("d")})

	s.up(t, db, set)

	log, err := s.runCommand(t.Context(), provide("main", db, set))

	require.NoError(t, err)
	assert.Equal(t, []map[string]any{
		{"level": "INFO", "msg": "up to date", "database": "main", "set": "app", "version": 4.0},
	}, log.records(t))
}

func testServingCommand(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	db := d.open(t)
	built := false

	err := kernelrun.Run(t.Context(), kernelrun.Options{},
		fx.NopLogger,
		migrate.Module,
		migrate.WithSettings(migrate.Settings{Lockers: s.lockers}),
		migrate.ProvideDatabase("main", func() migrate.Spec {
			built = true

			return migrate.Spec{DB: db, Sets: []migrate.Set{s.set("app", map[string]string{"1_a.sql": table("a")})}}
		}),
		fx.Invoke(func(*migrate.Migrator) {}),
		kernelrun.WithRunner("serve", func(context.Context) error { return nil }),
	)

	require.NoError(t, err)
	assert.False(t, built, "not even the constructor is called")
	assert.Empty(t, d.tableNames(t))
}

func TestCommandRefusesAWrongSetupBeforeUsingADatabase(t *testing.T) {
	t.Parallel()

	for name, test := range refusals() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			db, used := unusedDB(t)
			started := false
			opts := []fx.Option{fx.Invoke(func(lc fx.Lifecycle) {
				lc.Append(fx.StartHook(func() { started = true }))
			})}

			for name, sets := range test.databases {
				opts = append(opts, provide(name, db, sets...))
			}

			_, err := testDB{}.runCommand(t.Context(), opts...)

			require.ErrorIs(t, err, test.want)

			for _, text := range test.texts {
				require.ErrorContains(t, err, text)
			}

			assert.False(t, started, "the app's build fails")
			assert.False(t, used.Load())
		})
	}
}
