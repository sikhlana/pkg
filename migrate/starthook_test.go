package migrate_test

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/migrate"
)

// startHookSuite is the scenarios of the start hook.
func startHookSuite() map[string]scenario {
	return map[string]scenario{
		"a start hook makes the tables a command needs":        testStartHook,
		"a start hook fails":                                   testStartHookFails,
		"a start hook is interrupted":                          testStartHookInterrupted,
		"two start hooks beside a runner":                      testStartHooksBesideRunner,
		"a start hook for every command":                       testStartHookEveryCommand,
		"a start hook for one command":                         testStartHookOneCommand,
		"a start hook runs in the order modules are listed":    testStartHookOrder,
		"a start hook with nothing to do is quiet":             testStartHookUpToDate,
		"a start hook with nothing to do for a list is quiet":  testStartHookListUpToDate,
		"a start hook says what it did to a list of databases": testStartHookListMigrated,
		"a start hook says which databases it skipped":         testStartHookListSkipped,
	}
}

// work registers a one-shot command's work.
func work(f func(ctx context.Context) error) fx.Option {
	return kernelrun.WithOneShot("work", f)
}

// inserting returns work adding the row id to the table name.
func inserting(db *sql.DB, name, id string) fx.Option {
	return work(func(ctx context.Context) error {
		_, err := db.ExecContext(ctx, "INSERT INTO "+name+" (id) VALUES ("+id+")")

		return err
	})
}

// traced gives an app rec's tracer provider.
func traced(rec *telemetry) fx.Option {
	return fx.Supply(fx.Annotate(rec.tp, fx.As(new(trace.TracerProvider))))
}

// waitForRun waits until rec has the span of one run of a set, which ends once the run is done with its database. A
// start hook can outlive the app it's in: fx doesn't wait for it once the start's context has ended.
func waitForRun(t *testing.T, rec *telemetry) {
	t.Helper()

	require.Eventually(t, func() bool { return len(rec.spans.Ended()) == 1 }, 30*time.Second, 10*time.Millisecond)
}

func testStartHook(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	db := d.open(t)

	log, err := s.runCommand(t.Context(),
		provide(group("state", db, s.set("app", map[string]string{"1_notes.sql": table("notes")}))),
		migrate.ProvideStartHook("state"),
		inserting(db, "notes", "7"),
	)

	require.NoError(t, err)
	assert.Equal(t, []string{"applying migration: state app 1_notes.sql", "migration applied: state app 1_notes.sql"},
		fileLines(t, log))
	assert.Equal(t, []int64{7}, query[int64](t, d.open(t), "SELECT id FROM notes"))
}

func testStartHookFails(t *testing.T, s testDB) {
	db := s.newDatabase(t).open(t)
	worked := false

	_, err := s.runCommand(t.Context(),
		provide(group("state", db, s.set("app", map[string]string{"1_a.sql": up("DROP TABLE missing;")}))),
		provide(group("cache", db, s.set("cache", map[string]string{"1_b.sql": table("b")}))),
		migrate.ProvideStartHook("state", "cache"),
		work(func(context.Context) error {
			worked = true

			return nil
		}),
	)

	require.ErrorContains(t, err, `group "state": migrating set "app": applying 1_a.sql`)
	require.ErrorContains(t, err, "groups not run: cache")
	assert.True(t, s.isDriverError(err))
	assert.False(t, worked)
}

func testStartHookInterrupted(t *testing.T, s testDB) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	d, rec := s.newDatabase(t), newTelemetry(t)
	files := map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b"), "3_c.sql": table("c")}
	worked := false

	log, err := s.runCommand(ctx,
		traced(rec),
		provide(group("state", d.openHooked(t, stopBefore("b", cancel)), s.set("app", files))),
		migrate.ProvideStartHook("state"),
		work(func(context.Context) error {
			worked = true

			return nil
		}),
	)

	waitForRun(t, rec)

	require.ErrorIs(t, err, kernelrun.ErrInterrupted)
	assert.False(t, worked)
	assert.Equal(t, []string{
		"applying migration: state app 1_a.sql",
		"migration applied: state app 1_a.sql",
		"applying migration: state app 2_b.sql",
	}, fileLines(t, log))
	assert.Equal(t, []int64{1}, d.recorded(t, "goose_db_version_app"))
}

func testStartHooksBesideRunner(t *testing.T, s testDB) {
	log, err := s.runCommand(t.Context(),
		provide(group("reports", s.newDatabase(t).open(t),
			s.set("reports", map[string]string{"1_a.sql": table("a")}))),
		provide(group("state", s.newDatabase(t).open(t), s.set("app", map[string]string{"1_b.sql": table("b")}))),
		provide(group("cache", s.newDatabase(t).open(t), s.set("cache", map[string]string{"1_c.sql": table("c")}))),
		migrate.ProvideRunner("reports"),
		migrate.ProvideStartHook("state"),
		migrate.ProvideStartHook("cache"),
	)

	require.NoError(t, err)
	assert.Equal(t, []string{
		"applying migration: state app 1_b.sql",
		"migration applied: state app 1_b.sql",
		"applying migration: cache cache 1_c.sql",
		"migration applied: cache cache 1_c.sql",
		"applying migration: reports reports 1_a.sql",
		"migration applied: reports reports 1_a.sql",
	}, fileLines(t, log))
}

func testStartHookEveryCommand(t *testing.T, s testDB) {
	for _, first := range []string{"add", "list"} {
		d := s.newDatabase(t)
		db := d.open(t)
		shared := fx.Options(
			migrate.ProvideStartHook("state"),
			provide(group("state", db, s.set("app", map[string]string{"1_notes.sql": table("notes")}))),
		)
		commands := map[string]fx.Option{
			"add": inserting(db, "notes", "1"),
			"list": work(func(ctx context.Context) error {
				_, err := db.ExecContext(ctx, "UPDATE notes SET body = 'seen'")

				return err
			}),
		}

		_, err := s.runCommand(t.Context(), shared, commands[first])
		require.NoError(t, err, first)

		for name, command := range commands {
			if name == first {
				continue
			}

			_, err = s.runCommand(t.Context(), shared, command)
			require.NoError(t, err, name)
		}
	}
}

func testStartHookOneCommand(t *testing.T, s testDB) {
	var built builds

	d := s.newDatabase(t)
	shared := built.provide(group("state", d.open(t), s.set("app", map[string]string{"1_a.sql": table("a")})))
	done := work(func(context.Context) error { return nil })

	_, err := s.runCommand(t.Context(), shared, done)

	require.NoError(t, err)
	assert.Empty(t, built.names, "the hook's group isn't built")
	assert.Empty(t, d.tableNames(t))

	_, err = s.runCommand(t.Context(), shared, done, migrate.ProvideStartHook("state"))

	require.NoError(t, err)
	assert.Equal(t, []string{"state"}, built.names)
	assert.Contains(t, d.tableNames(t), "a")
}

// testStartHookOrder keeps the README's advice on where to list the hook true: a module listed before it finds no
// tables as it starts, and one listed after it does.
func testStartHookOrder(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	seen := make(map[string][]string)
	reader := func(name string) fx.Option {
		return fx.Module(name, fx.Invoke(func(lc fx.Lifecycle) {
			lc.Append(fx.StartHook(func() { seen[name] = d.tableNames(t) }))
		}))
	}

	_, err := s.runCommand(t.Context(),
		provide(group("state", d.open(t), s.set("app", map[string]string{"1_a.sql": table("a")}))),
		reader("before"),
		migrate.ProvideStartHook("state"),
		reader("after"),
		work(func(context.Context) error { return nil }),
	)

	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"before": nil, "after": {"a", "goose_db_version_app"}}, seen)
}

// startHookLines runs an app whose start hook names g, and returns the records it logged about migrations, at debug and
// above.
func (s testDB) startHookLines(t *testing.T, g *migrate.Group) []map[string]any {
	t.Helper()

	log, err := s.runApp(t.Context(), slog.LevelDebug, kernelrun.Options{},
		provide(g), migrate.ProvideStartHook(g.Name), work(func(context.Context) error { return nil }))
	require.NoError(t, err)

	var got []map[string]any

	for _, record := range log.records(t) {
		// kernelrun logs the app's lifecycle at debug, never with a database or a group.
		if record["database"] != nil || record["group"] != nil {
			delete(record, "duration")

			got = append(got, record)
		}
	}

	return got
}

func testStartHookUpToDate(t *testing.T, s testDB) {
	g := group("state", s.newDatabase(t).open(t), s.set("app", map[string]string{"3_c.sql": table("c")}))

	assert.Equal(t, []map[string]any{
		{
			"level": "INFO", "msg": "applying migration", "database": "state", "set": "app", "version": 3.0,
			"file": "3_c.sql",
		},
		{
			"level": "INFO", "msg": "migration applied", "database": "state", "set": "app", "version": 3.0,
			"file": "3_c.sql",
		},
	}, s.startHookLines(t, g))
	assert.Equal(t, []map[string]any{
		{"level": "DEBUG", "msg": "up to date", "database": "state", "set": "app", "version": 3.0},
	}, s.startHookLines(t, g))
}

func testStartHookListUpToDate(t *testing.T, s testDB) {
	var (
		r       tenants
		targets []migrate.Target
		want    []map[string]any
	)

	set := s.set("tenant", map[string]string{"1_a.sql": table("a")})

	for _, name := range []string{"acme", "bolt", "corp"} {
		d := s.newDatabase(t)
		s.up(t, d.open(t), set)

		targets = append(targets, r.target(t, name, d, nil))
		want = append(want, map[string]any{
			"level":    "DEBUG",
			"msg":      "up to date",
			"group":    "tenants",
			"database": name,
			"set":      "tenant",
			"version":  1.0,
		})
	}

	want = append(want, map[string]any{
		"level":    "DEBUG",
		"msg":      "databases migrated",
		"group":    "tenants",
		"migrated": 3.0,
		"skipped":  0.0,
		"failed":   0.0,
	})

	assert.Equal(t, want, s.startHookLines(t, listing("tenants", listed(targets...), set)))
}

func testStartHookListMigrated(t *testing.T, s testDB) {
	var r tenants

	target := r.target(t, "acme", s.newDatabase(t), nil)
	set := s.set("tenant", map[string]string{"1_a.sql": table("a")})
	lines := s.startHookLines(t, listing("tenants", listed(target), set))

	require.Len(t, lines, 3)
	assert.Equal(t, map[string]any{
		"level":    "INFO",
		"msg":      "databases migrated",
		"group":    "tenants",
		"migrated": 1.0,
		"skipped":  0.0,
		"failed":   0.0,
	}, lines[2])
}

func testStartHookListSkipped(t *testing.T, s testDB) {
	set := s.set("tenant", map[string]string{"1_a.sql": table("a")})

	assert.Equal(t, []map[string]any{
		{
			"level": "WARN", "msg": "database skipped", "group": "tenants", "database": "acme",
			"error": "opening: skipped",
		},
		{
			"level": "DEBUG", "msg": "databases migrated", "group": "tenants", "migrated": 0.0, "skipped": 1.0,
			"failed": 0.0,
		},
	}, s.startHookLines(t, listing("tenants", listed(failing("acme", migrate.ErrSkip)), set)))
}

// testStartHookLimit runs a file that takes longer than the app may take to start.
func testStartHookLimit(t *testing.T, s serverDB) {
	d, rec := s.newDatabase(t), newTelemetry(t)
	files := map[string]string{"1_a.sql": table("a")}

	s.up(t, d.open(t), s.set("app", files))

	files["2_slow.sql"] = up(s.sleep)
	stopped, worked := false, false

	_, err := s.runApp(t.Context(), slog.LevelInfo, kernelrun.Options{StartTimeout: 5 * time.Second},
		traced(rec),
		fx.Module("earlier", fx.Invoke(func(lc fx.Lifecycle) {
			lc.Append(fx.StopHook(func() { stopped = true }))
		})),
		provide(group("state", d.open(t), s.set("app", files))),
		migrate.ProvideStartHook("state"),
		work(func(context.Context) error {
			worked = true

			return nil
		}),
	)

	waitForRun(t, rec)

	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, kernelrun.ErrInterrupted)
	require.ErrorContains(t, err, `group "state": migrating set "app": applying 2_slow.sql`)
	assert.True(t, stopped, "the app still has time to run its stop hooks")
	assert.False(t, worked)
	assert.Equal(t, []int64{1}, d.recorded(t, "goose_db_version_app"))
}

// testStartHookLocked has another run hold the lock for longer than the app may take to start.
func testStartHookLocked(t *testing.T, s serverDB) {
	d, rec := s.newDatabase(t), newTelemetry(t)
	s.hold(t, d)

	log, err := s.runApp(t.Context(), slog.LevelInfo, kernelrun.Options{StartTimeout: 3 * time.Second},
		traced(rec),
		provide(group("state", d.open(t), s.set("app", map[string]string{"1_a.sql": table("a")}))),
		migrate.ProvideStartHook("state"),
		work(func(context.Context) error { return errors.New("worked") }),
	)

	waitForRun(t, rec)

	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, migrate.ErrLockWait)
	require.ErrorContains(t, err, `group "state"`)
	assert.Equal(t, []string{"waiting for the migration lock"}, log.messages(t))
	assert.Empty(t, d.tableNames(t))
}

// testStartHooksAtOnce starts two apps on one new database, as a server's replicas start.
func testStartHooksAtOnce(t *testing.T, s serverDB) {
	d := s.newDatabase(t)
	files := map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b"), "3_c.sql": table("c")}
	errs, logs := make([]error, 2), make([]*logBuffer, 2)

	var wg sync.WaitGroup

	for i := range errs {
		db := d.open(t)

		wg.Go(func() {
			logs[i], errs[i] = s.runApp(t.Context(), slog.LevelInfo, kernelrun.Options{StartTimeout: time.Minute},
				provide(group("state", db, s.set("app", files))),
				migrate.ProvideStartHook("state"),
				work(func(context.Context) error { return nil }),
			)
		})
	}

	wg.Wait()

	require.NoError(t, errors.Join(errs...))
	assert.Len(t, append(fileLines(t, logs[0]), fileLines(t, logs[1])...), 2*len(files), "each file is applied once")
	assert.Equal(t, []int64{1, 2, 3}, d.recorded(t, "goose_db_version_app"))
}

// startHookDeadline starts an app with start, whose start hook lists a group's databases, and returns the time the hook
// has left when it does, or 0 when its context has no deadline.
func startHookDeadline(t *testing.T, start func(opts ...fx.Option) error) time.Duration {
	t.Helper()

	var left time.Duration

	list := func(ctx context.Context) ([]migrate.Target, error) {
		if deadline, ok := ctx.Deadline(); ok {
			left = time.Until(deadline)
		}

		return nil, nil
	}

	require.NoError(t, start(
		fx.NopLogger,
		migrate.Module,
		provide(listing("tenants", list, set("app"))),
		migrate.ProvideStartHook("tenants"),
		work(func(context.Context) error { return nil }),
	))

	return left
}

func TestStartHookEndsBeforeTheStartsDeadline(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		timeout time.Duration
		want    time.Duration
	}{
		"kernelrun's default":   {want: 14 * time.Second},
		"two seconds":           {timeout: 2 * time.Second, want: time.Second},
		"less than two seconds": {timeout: time.Second, want: 500 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				assert.Equal(t, test.want, startHookDeadline(t, func(opts ...fx.Option) error {
					return kernelrun.Run(t.Context(), kernelrun.Options{StartTimeout: test.timeout}, opts...)
				}))
			})
		})
	}
}

func TestStartHookWithoutADeadline(t *testing.T) {
	t.Parallel()

	assert.Zero(t, startHookDeadline(t, func(opts ...fx.Option) error {
		return fx.New(opts...).Start(t.Context())
	}))
}
