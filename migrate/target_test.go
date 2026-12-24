package migrate_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/migrate"
)

// targetSuite is the scenarios of Migrator.UpEach.
func targetSuite() map[string]scenario {
	return map[string]scenario{
		"one tenant of three fails":             testOneTargetFails,
		"a tenant's first set fails":            testTargetSetFails,
		"a tenant can't be opened":              testTargetDoesNotOpen,
		"a tenant is skipped":                   testTargetSkipped,
		"the list is stopped part way":          testTargetsStopped,
		"tenants already up to date log a line": testTargetsUpToDate,
		"tenants are counted, never named":      testTargetsMeasured,
	}
}

// tenants opens databases for UpEach, recording what it does with them.
type tenants struct {
	opened   []string
	released []string

	// open is how many are open, and most the most there have been at once.
	open int
	most int
}

// target returns the Target name on d, whose connections call h's hooks unless h is nil. Its release requires the pool
// to have been closed first.
func (r *tenants) target(t *testing.T, name string, d database, h *hooks) migrate.Target {
	t.Helper()

	return migrate.Target{Name: name, Open: func(context.Context) (*sql.DB, func(), error) {
		db, release := d.connect(t, h)
		db.SetMaxOpenConns(1)

		r.opened = append(r.opened, name)
		r.open++
		r.most = max(r.most, r.open)

		return db, func() {
			require.EqualError(t, db.PingContext(t.Context()), "sql: database is closed")

			if release != nil {
				release()
			}

			r.open--
			r.released = append(r.released, name)
		}, nil
	}}
}

// failing returns the Target name, whose Open fails with err.
func failing(name string, err error) migrate.Target {
	return migrate.Target{Name: name, Open: func(context.Context) (*sql.DB, func(), error) { return nil, nil, err }}
}

func testOneTargetFails(t *testing.T, s testDB) {
	var r tenants

	a, b, c := s.newDatabase(t), s.newDatabase(t), s.newDatabase(t)
	exec(t, b.open(t), createTable("orders"))

	summary, err := s.migrator(t, migrate.Params{}).UpEach(t.Context(),
		[]migrate.Set{s.set("app", map[string]string{"1_orders.sql": table("orders")})},
		[]migrate.Target{r.target(t, "acme", a, nil), r.target(t, "bolt", b, nil), r.target(t, "corp", c, nil)},
	)

	assert.Equal(t, migrate.Summary{Migrated: 2, Failed: 1}, summary)
	require.ErrorContains(t, err, `database "bolt"`)
	assert.NotContains(t, err.Error(), "acme")
	assert.NotContains(t, err.Error(), "corp")
	assert.True(t, s.isDriverError(err))

	failure, ok := errors.AsType[*migrate.MigrationError](err)
	require.True(t, ok)
	assert.Equal(t, int64(1), failure.Version)

	assert.Contains(t, a.tableNames(t), "orders")
	assert.Contains(t, c.tableNames(t), "orders")
	assert.Equal(t, []string{"acme", "bolt", "corp"}, r.opened)
	assert.Equal(t, r.opened, r.released, "each is closed and released, the failed one too")
	assert.Equal(t, 1, r.most, "one is open at a time")
}

func testTargetSetFails(t *testing.T, s testDB) {
	var r tenants

	a, b := s.newDatabase(t), s.newDatabase(t)
	exec(t, a.open(t), createTable("outbox"))

	summary, err := s.migrator(t, migrate.Params{}).UpEach(t.Context(),
		[]migrate.Set{
			s.set("outbox", map[string]string{"1_outbox.sql": table("outbox")}),
			s.set("app", map[string]string{"1_orders.sql": table("orders")}),
		},
		[]migrate.Target{r.target(t, "acme", a, nil), r.target(t, "bolt", b, nil)},
	)

	assert.Equal(t, migrate.Summary{Migrated: 1, Failed: 1}, summary)
	require.ErrorContains(t, err, `"acme"`)
	assert.NotContains(t, a.tableNames(t), "orders")
	assert.Subset(t, b.tableNames(t), []string{"orders", "outbox"})
}

func testTargetDoesNotOpen(t *testing.T, s testDB) {
	var r tenants

	errRefused := errors.New("connection refused")

	summary, err := s.migrator(t, migrate.Params{}).UpEach(t.Context(),
		[]migrate.Set{s.set("app", map[string]string{"1_a.sql": table("a")})},
		[]migrate.Target{failing("acme", errRefused), r.target(t, "bolt", s.newDatabase(t), nil)},
	)

	assert.Equal(t, migrate.Summary{Migrated: 1, Failed: 1}, summary)
	require.ErrorIs(t, err, errRefused)
	assert.ErrorContains(t, err, `"acme"`)
}

func testTargetSkipped(t *testing.T, s testDB) {
	var r tenants

	logger, log := newLog(slog.LevelWarn)

	summary, err := s.migrator(t, migrate.Params{Logger: logger}).UpEach(t.Context(),
		[]migrate.Set{s.set("app", map[string]string{"1_a.sql": table("a")})},
		[]migrate.Target{
			failing("acme", fmt.Errorf("no credentials: %w", migrate.ErrSkip)),
			r.target(t, "bolt", s.newDatabase(t), nil),
		},
	)

	require.NoError(t, err)
	assert.Equal(t, migrate.Summary{Migrated: 1, Skipped: 1}, summary)

	records := log.records(t)

	require.Len(t, records, 1)
	assert.Equal(t, "WARN", records[0]["level"])
	assert.Equal(t, "acme", records[0]["database"])
	assert.Contains(t, records[0]["error"], "no credentials")
}

func testTargetsStopped(t *testing.T, s testDB) {
	var r tenants

	errDeploy := errors.New("deploy cancelled")

	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)

	stop := &hooks{beforeExec: func(stmt string) error {
		if strings.Contains(stmt, "TABLE a ") {
			cancel(errDeploy)
		}

		return nil
	}}

	summary, err := s.migrator(t, migrate.Params{}).UpEach(ctx,
		[]migrate.Set{s.set("app", map[string]string{"1_a.sql": table("a")})},
		[]migrate.Target{
			r.target(t, "acme", s.newDatabase(t), nil),
			r.target(t, "bolt", s.newDatabase(t), stop),
			r.target(t, "corp", s.newDatabase(t), nil),
		},
	)

	assert.Equal(t, migrate.Summary{Migrated: 1, Failed: 1}, summary)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, errDeploy)
	require.ErrorContains(t, err, `database "bolt"`)
	require.ErrorContains(t, err, "databases not reached: 1")
	assert.Equal(t, []string{"acme", "bolt"}, r.released)
	assert.Equal(t, r.released, r.opened)
}

func testTargetsUpToDate(t *testing.T, s testDB) {
	var r tenants

	sets := []migrate.Set{s.set("app", map[string]string{"1_a.sql": table("a")})}

	var targets []migrate.Target

	for _, name := range []string{"acme", "bolt", "corp"} {
		d := s.newDatabase(t)
		s.up(t, d.open(t), sets[0])

		targets = append(targets, r.target(t, name, d, nil))
	}

	logger, log := newLog(slog.LevelDebug)

	summary, err := s.migrator(t, migrate.Params{Logger: logger}).UpEach(t.Context(), sets, targets)

	require.NoError(t, err)
	assert.Equal(t, migrate.Summary{Migrated: 3}, summary)
	assert.Equal(t, []map[string]any{
		{"level": "DEBUG", "msg": "up to date", "database": "acme", "set": "app", "version": 1.0},
		{"level": "DEBUG", "msg": "up to date", "database": "bolt", "set": "app", "version": 1.0},
		{"level": "DEBUG", "msg": "up to date", "database": "corp", "set": "app", "version": 1.0},
		{"level": "INFO", "msg": "databases migrated", "migrated": 3.0, "skipped": 0.0, "failed": 0.0},
	}, log.records(t))
}

func testTargetsMeasured(t *testing.T, s testDB) {
	var r tenants

	rec := newTelemetry(t)

	_, err := s.migrator(t, rec.params(nil)).UpEach(t.Context(),
		[]migrate.Set{s.set("app", map[string]string{"1_a.sql": table("a")})},
		[]migrate.Target{
			r.target(t, "acme", s.newDatabase(t), nil),
			r.target(t, "bolt", s.newDatabase(t), nil),
			failing("corp", errors.New("connection refused")),
			failing("dyne", migrate.ErrSkip),
		},
	)
	require.Error(t, err)

	assert.Equal(t, map[string]int64{"migrated": 2, "failed": 1, "skipped": 1},
		rec.counts(t, "migrate.targets", "migrate.outcome"))
	assert.Equal(t, map[string]uint64{"app succeeded": 2}, rec.runs(t))

	metrics := fmt.Sprintf("%+v", rec.metrics(t))

	for _, name := range []string{"acme", "bolt", "corp", "dyne"} {
		assert.NotContains(t, metrics, name)
	}

	var names []string

	for _, span := range rec.spans.Ended() {
		name, _ := attributes(span)["migrate.database"].(string)
		names = append(names, name)
	}

	assert.Equal(t, []string{"acme", "bolt"}, names, "spans carry the database's name")
}

// testNoConnectionLeft gives UpEach the pool and release an app would, unwatched.
func testNoConnectionLeft(t *testing.T, s serverDB) {
	bad := s.newDatabase(t)
	exec(t, bad.open(t), createTable("a"))

	databases := []database{s.newDatabase(t), bad, s.newDatabase(t)}

	var targets []migrate.Target

	for i, d := range databases {
		targets = append(targets, migrate.Target{
			Name: fmt.Sprintf("tenant%d", i),
			Open: func(context.Context) (*sql.DB, func(), error) {
				db, release := d.connect(t, nil)

				return db, release, nil
			},
		})
	}

	summary, err := s.migrator(t, migrate.Params{}).UpEach(t.Context(),
		[]migrate.Set{s.set("app", map[string]string{"1_a.sql": table("a")})}, targets)

	require.Error(t, err)
	assert.Equal(t, migrate.Summary{Migrated: 2, Failed: 1}, summary)

	for _, d := range slices.Delete(slices.Clone(databases), 1, 2) {
		watch := d.open(t)

		// A server ends a closed connection's session in its own time.
		assert.Eventually(t, func() bool { return len(query[int64](t, watch, s.others)) == 0 },
			5*time.Second, 10*time.Millisecond)
	}
}

func TestUpEachOpensNothingForARefusedSet(t *testing.T) {
	t.Parallel()

	unversioned := set("app")
	unversioned.Files = named("add_orders.sql")

	mysqlSet := set("audit")
	mysqlSet.Dialect = migrate.MySQL

	for name, test := range map[string]struct {
		sets []migrate.Set
		want error
	}{
		"a bad file":     {sets: []migrate.Set{unversioned}, want: migrate.ErrInvalidFile},
		"mixed dialects": {sets: []migrate.Set{set("app"), mysqlSet}, want: migrate.ErrMixedDialects},
		"no sets":        {want: migrate.ErrNothingToMigrate},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			opened := false
			target := migrate.Target{Name: "acme", Open: func(context.Context) (*sql.DB, func(), error) {
				opened = true

				return nil, nil, errors.New("opened")
			}}

			summary, err := newMigrator(t, migrate.Settings{}, migrate.Params{}).
				UpEach(t.Context(), test.sets, []migrate.Target{target})

			require.ErrorIs(t, err, test.want)
			assert.Zero(t, summary)
			assert.False(t, opened)
		})
	}
}

func TestUpEachOfNothing(t *testing.T) {
	t.Parallel()

	logger, log := newLog(slog.LevelInfo)

	summary, err := newMigrator(t, migrate.Settings{}, migrate.Params{Logger: logger}).
		UpEach(t.Context(), []migrate.Set{set("app")}, nil)

	require.NoError(t, err)
	assert.Zero(t, summary)
	assert.Equal(t, []string{"databases migrated"}, log.messages(t))
}

func TestUpEachWithAnEndedContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	summary, err := newMigrator(t, migrate.Settings{}, migrate.Params{}).UpEach(ctx, []migrate.Set{set("app")},
		[]migrate.Target{failing("acme", errors.New("opened")), failing("bolt", errors.New("opened"))})

	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "databases not reached: 2")
	assert.NotContains(t, err.Error(), "opened")
	assert.Zero(t, summary)
}
