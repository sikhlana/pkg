package migrate_test

import (
	"context"
	"database/sql"
	"errors"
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

// runnerSuite is the scenarios of a command running the migrate runner.
func runnerSuite() map[string]scenario {
	return map[string]scenario{
		"two commands name a group each":                      testTwoCommands,
		"a command names several groups":                      testCommand,
		"a command names a group twice":                       testCommandNamesTwice,
		"a command stops at a failed group":                   testCommandGroupFails,
		"a command is stopped during a file":                  testCommandStoppedDuringFile,
		"a command is stopped between groups":                 testCommandStoppedBetweenGroups,
		"a command is stopped between sets":                   testCommandStoppedBetweenSets,
		"a command reads a folder its config names":           testCommandFolderFromConfig,
		"a command without the runner migrates nothing":       testServingCommand,
		"a command says a database was already up to date":    testCommandUpToDate,
		"a command isn't affected by a group it doesn't name": testCommandIgnoresABadGroup,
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

// runCommand runs a command listing migrate's Module and opts, and returns its error and what it logged at info.
func (s testDB) runCommand(ctx context.Context, opts ...fx.Option) (*logBuffer, error) {
	return s.runApp(ctx, slog.LevelInfo, kernelrun.Options{}, opts...)
}

// runApp runs an app listing migrate's Module and opts, and returns its error and what it logged at level and above.
func (s testDB) runApp(
	ctx context.Context,
	level slog.Level,
	o kernelrun.Options,
	opts ...fx.Option,
) (*logBuffer, error) {
	logger, log := newLog(level)

	err := kernelrun.Run(ctx, o,
		fx.NopLogger,
		migrate.Module,
		migrate.WithSettings(migrate.Settings{Lockers: s.lockers}),
		fx.Supply(logger),
		fx.Options(opts...),
	)

	return log, err
}

// provide defines the group g in an app.
func provide(g *migrate.Group) fx.Option {
	return migrate.ProvideGroup(g.Name, func() migrate.Spec { return g.Spec })
}

// builds records which groups an app builds.
type builds struct {
	names []string
}

// provide defines each of groups in an app, recording its name when it's built.
func (b *builds) provide(groups ...*migrate.Group) fx.Option {
	opts := make([]fx.Option, 0, len(groups))

	for _, g := range groups {
		opts = append(opts, migrate.ProvideGroup(g.Name, func() migrate.Spec {
			b.names = append(b.names, g.Name)

			return g.Spec
		}))
	}

	return fx.Options(opts...)
}

func testTwoCommands(t *testing.T, s testDB) {
	var (
		built builds
		r     tenants
	)

	main, acme := s.newDatabase(t), s.newDatabase(t)
	groups := built.provide(
		group("main", main.open(t), s.set("app", map[string]string{"1_orders.sql": table("orders")})),
		listing("tenants", listed(r.target(t, "acme", acme, nil)),
			s.set("tenant", map[string]string{"1_carts.sql": table("carts")})),
	)

	log, err := s.runCommand(t.Context(), groups, migrate.ProvideRunner("main"))

	require.NoError(t, err)
	assert.Equal(t, []string{"main"}, built.names, "the other group isn't built")
	assert.Empty(t, r.opened)
	assert.Equal(t, []string{"applying migration: main app 1_orders.sql", "migration applied: main app 1_orders.sql"},
		fileLines(t, log))

	built.names = nil
	log, err = s.runCommand(t.Context(), groups, migrate.ProvideRunner("tenants"))

	require.NoError(t, err)
	assert.Equal(t, []string{"tenants"}, built.names, "the other group isn't built")
	assert.Equal(t,
		[]string{"applying migration: acme tenant 1_carts.sql", "migration applied: acme tenant 1_carts.sql"},
		fileLines(t, log))
	assert.Equal(t, []string{"goose_db_version_app", "orders"}, main.tableNames(t))
	assert.Equal(t, []string{"carts", "goose_db_version_tenant"}, acme.tableNames(t))
}

func testCommand(t *testing.T, s testDB) {
	var r tenants

	main, acme, audit := s.newDatabase(t), s.newDatabase(t), s.newDatabase(t)
	list := func(context.Context) ([]migrate.Target, error) {
		assert.Subset(t, main.tableNames(t), []string{"orders", "outbox"}, "the main database is done")

		return []migrate.Target{r.target(t, "acme", acme, nil)}, nil
	}

	log, err := s.runCommand(t.Context(),
		provide(group("audit", audit.open(t), s.set("audit", map[string]string{"1_audit.sql": table("audit")}))),
		provide(listing("tenants", list, s.set("tenant", map[string]string{"1_carts.sql": table("carts")}))),
		provide(group("main", main.open(t),
			s.set("outbox", map[string]string{"1_outbox.sql": table("outbox")}),
			s.set("app", map[string]string{"1_orders.sql": table("orders")}),
		)),
		migrate.ProvideRunner("main", "tenants", "audit"),
	)

	require.NoError(t, err)
	assert.Equal(t, []string{
		"applying migration: main outbox 1_outbox.sql",
		"migration applied: main outbox 1_outbox.sql",
		"applying migration: main app 1_orders.sql",
		"migration applied: main app 1_orders.sql",
		"applying migration: acme tenant 1_carts.sql",
		"migration applied: acme tenant 1_carts.sql",
		"applying migration: audit audit 1_audit.sql",
		"migration applied: audit audit 1_audit.sql",
	}, fileLines(t, log))
}

func testCommandNamesTwice(t *testing.T, s testDB) {
	log, err := s.runCommand(t.Context(),
		provide(group("main", s.newDatabase(t).open(t), s.set("app", map[string]string{"1_a.sql": table("a")}))),
		migrate.ProvideRunner("main", "main"),
	)

	require.NoError(t, err)
	assert.Equal(t, []string{"applying migration", "migration applied", "up to date"}, log.messages(t))
}

func testCommandGroupFails(t *testing.T, s testDB) {
	main, audit := s.newDatabase(t), s.newDatabase(t)

	log, err := s.runCommand(t.Context(),
		provide(group("audit", audit.open(t), s.set("audit", map[string]string{"1_c.sql": table("c")}))),
		provide(group("main", main.open(t),
			s.set("outbox", map[string]string{"1_a.sql": up("DROP TABLE missing;")}),
			s.set("app", map[string]string{"1_b.sql": table("b")}),
		)),
		migrate.ProvideRunner("main", "audit"),
	)

	require.ErrorContains(t, err, `group "main"`)
	require.ErrorContains(t, err, "groups not run: audit")
	require.NotErrorIs(t, err, kernelrun.ErrInterrupted)
	assert.True(t, s.isDriverError(err))
	assert.Equal(t, []string{"applying migration: main outbox 1_a.sql"}, fileLines(t, log))
	assert.NotContains(t, main.tableNames(t), "b")
	assert.Empty(t, audit.tableNames(t))
}

func testCommandStoppedDuringFile(t *testing.T, s testDB) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	main, audit := s.newDatabase(t), s.newDatabase(t)
	mainDB := main.openHooked(t, stopBefore("a", cancel))

	log, err := s.runCommand(ctx,
		provide(group("main", mainDB, s.set("app", map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b")}))),
		provide(group("audit", audit.open(t), s.set("audit", map[string]string{"1_c.sql": table("c")}))),
		migrate.ProvideRunner("main", "audit"),
	)

	require.ErrorIs(t, err, kernelrun.ErrInterrupted)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, `group "main"`)
	require.ErrorContains(t, err, "groups not run: audit")
	assert.Equal(t, []string{"applying migration: main app 1_a.sql"}, fileLines(t, log))
	assert.Empty(t, audit.tableNames(t))
}

// stopBefore returns hooks calling stop as the table name is about to be created.
func stopBefore(name string, stop func()) *hooks {
	return &hooks{beforeExec: func(stmt string) error {
		if strings.Contains(stmt, "TABLE "+name+" ") {
			stop()
		}

		return nil
	}}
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
	db := d.openHooked(t, stopBefore(name, func() { last = true }))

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

func testCommandStoppedBetweenGroups(t *testing.T, s testDB) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	main, audit := s.newDatabase(t), s.newDatabase(t)
	mainDB, stopping := s.stopAfter(t, main, "a", cancel)
	s.lockers = stopping

	_, err := s.runCommand(ctx,
		provide(group("main", mainDB, s.set("app", map[string]string{"1_a.sql": table("a")}))),
		provide(group("audit", audit.open(t), s.set("audit", map[string]string{"1_b.sql": table("b")}))),
		migrate.ProvideRunner("main", "audit"),
	)

	require.ErrorIs(t, err, kernelrun.ErrInterrupted)
	require.ErrorContains(t, err, "groups not run: audit")
	assert.NotContains(t, err.Error(), "main")
	assert.Equal(t, []int64{1}, main.recorded(t, "goose_db_version_app"))
	assert.Empty(t, audit.tableNames(t))
}

func testCommandStoppedBetweenSets(t *testing.T, s testDB) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	d := s.newDatabase(t)
	db, stopping := s.stopAfter(t, d, "a", cancel)
	s.lockers = stopping

	_, err := s.runCommand(ctx,
		provide(group("main", db,
			s.set("outbox", map[string]string{"1_a.sql": table("a")}),
			s.set("app", map[string]string{"1_b.sql": table("b")}),
		)),
		migrate.ProvideRunner("main"),
	)

	require.ErrorIs(t, err, kernelrun.ErrInterrupted)
	require.ErrorContains(t, err, `group "main": set "app" not run`)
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
		migrate.ProvideGroup("main", func(c appConfig) migrate.Spec {
			return migrate.Spec{DB: db, Sets: []migrate.Set{
				{Name: "app", Dialect: s.dialect, Files: folder(c.Migrations)},
			}}
		}),
		migrate.ProvideRunner("main"),
	)

	require.NoError(t, err)
	assert.Equal(t, []int64{1}, d.recorded(t, "goose_db_version_app"))
}

func testCommandUpToDate(t *testing.T, s testDB) {
	db := s.newDatabase(t).open(t)
	set := s.set("app", map[string]string{"4_d.sql": table("d")})

	s.up(t, db, set)

	log, err := s.runCommand(t.Context(), provide(group("main", db, set)), migrate.ProvideRunner("main"))

	require.NoError(t, err)
	assert.Equal(t, []map[string]any{
		{"level": "INFO", "msg": "up to date", "database": "main", "set": "app", "version": 4.0},
	}, log.records(t))
}

func testCommandIgnoresABadGroup(t *testing.T, s testDB) {
	db := s.newDatabase(t).open(t)

	_, err := s.runCommand(t.Context(),
		provide(group("main", db, s.set("app", map[string]string{"1_a.sql": table("a")}))),
		provide(group("audit", db, s.set("audit", map[string]string{"add_b.sql": table("b")}))),
		migrate.ProvideRunner("main"),
	)

	require.NoError(t, err)
}

func testServingCommand(t *testing.T, s testDB) {
	var built builds

	d := s.newDatabase(t)

	_, err := s.runCommand(t.Context(),
		built.provide(group("main", d.open(t), s.set("app", map[string]string{"1_a.sql": table("a")}))),
		fx.Invoke(func(*migrate.Migrator) {}),
		kernelrun.WithRunner("serve", func(context.Context) error { return nil }),
	)

	require.NoError(t, err)
	assert.Empty(t, built.names, "not even the constructor is called")
	assert.Empty(t, d.tableNames(t))
}

// TestAppRefusesAWrongSetupBeforeUsingADatabase gives the groups refused to a runner and to a start hook.
func TestAppRefusesAWrongSetupBeforeUsingADatabase(t *testing.T) {
	t.Parallel()

	db, used := unusedDB(t)

	for by, pick := range map[string]func(names ...string) fx.Option{
		"a runner":     migrate.ProvideRunner,
		"a start hook": migrate.ProvideStartHook,
	} {
		for name, test := range refusals(db) {
			t.Run(name+", by "+by, func(t *testing.T) {
				t.Parallel()

				var names []string

				for _, g := range test.groups {
					names = append(names, g.Name)
				}

				started := false

				_, err := testDB{}.runCommand(t.Context(),
					(&builds{}).provide(test.groups...),
					fx.Invoke(func(lc fx.Lifecycle) { lc.Append(fx.StartHook(func() { started = true })) }),
					pick(names...),
					kernelrun.WithOneShot("work", func(context.Context) error { return nil }),
				)

				test.requireRefused(t, err, used.Load())
				assert.False(t, started, "the app's build fails")
			})
		}
	}
}

// TestAppRefusesBadNames gives a runner and a start hook names they can't use.
func TestAppRefusesBadNames(t *testing.T) {
	t.Parallel()

	db, used := unusedDB(t)

	for by, pick := range map[string]func(names ...string) fx.Option{
		"a runner":     migrate.ProvideRunner,
		"a start hook": migrate.ProvideStartHook,
	} {
		t.Run(by, func(t *testing.T) {
			t.Parallel()

			var built builds

			run := func(opts ...fx.Option) error {
				_, err := testDB{}.runCommand(t.Context(), append(opts,
					kernelrun.WithOneShot("work", func(context.Context) error { return errors.New("ran") }))...)

				return err
			}
			groups := built.provide(group("main", db, set("app")), group("audit", db, set("audit")))

			err := run(groups, pick("main", "mian"))
			require.ErrorIs(t, err, migrate.ErrUnknownGroup)
			require.ErrorContains(t, err, "unknown group: mian; defined: audit, main")

			err = run(pick("main"))
			require.ErrorIs(t, err, migrate.ErrUnknownGroup)
			require.ErrorContains(t, err, "none defined")

			err = run(groups, pick())
			require.ErrorIs(t, err, migrate.ErrNothingToMigrate)

			err = run(groups, pick("main", "Audit"))
			require.ErrorIs(t, err, migrate.ErrInvalidName)
			require.ErrorContains(t, err, "Audit")

			// The group exists, so what's reported is the pool its constructor takes.
			err = run(pick("tenants"), migrate.ProvideGroup("tenants",
				func(db *sql.DB) migrate.Spec { return migrate.Spec{DB: db, Sets: []migrate.Set{set("app")}} },
				fx.ParamTags(`name:"pool:tenants"`)))
			require.NotErrorIs(t, err, migrate.ErrUnknownGroup)
			require.ErrorContains(t, err, `*sql.DB[name="pool:tenants"]`)

			assert.Empty(t, built.names)
			assert.False(t, used.Load())
		})
	}
}

func TestCommandHasOneMigrateRunner(t *testing.T) {
	t.Parallel()

	db, used := unusedDB(t)

	_, err := testDB{}.runCommand(t.Context(),
		provide(group("main", db, set("app"))),
		provide(group("audit", db, set("audit"))),
		migrate.ProvideRunner("main"),
		migrate.ProvideRunner("audit"),
	)

	require.ErrorIs(t, err, kernelrun.ErrDuplicateRunner)
	require.ErrorContains(t, err, migrate.DefaultRunnerName)
	assert.False(t, used.Load())
}
