package migrate_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/migrate"
)

// groupSuite is the scenarios of groups, applied by Migrator.UpAll or a command.
func groupSuite() map[string]scenario {
	return map[string]scenario{
		"two groups give one database different sets": testDifferentSetsOneDatabase,
		"two groups give one database the same set":   testOneSetInTwoGroups,
		"tenants are listed from the main database":   testTenantsListedFromMain,
		"one of a group's databases fails":            testGroupTargetFails,
		"a group's databases can't be listed":         testListFails,
		"a group lists no databases":                  testEmptyList,
		"a failed group stops the later ones":         testGroupFails,
		"a run is stopped between groups":             testStoppedBetweenGroups,
		"logs and spans name a group's databases":     testGroupsObserved,
	}
}

// group returns the group name, db taking sets.
func group(name string, db *sql.DB, sets ...migrate.Set) *migrate.Group {
	return &migrate.Group{Name: name, DB: db, Sets: sets}
}

// listing returns the group name, each of the databases list returns taking sets.
func listing(name string, list migrate.TargetsFunc, sets ...migrate.Set) *migrate.Group {
	return &migrate.Group{Name: name, Targets: list, Sets: sets}
}

// listed returns a TargetsFunc returning targets.
func listed(targets ...migrate.Target) migrate.TargetsFunc {
	return func(context.Context) ([]migrate.Target, error) { return targets, nil }
}

func testDifferentSetsOneDatabase(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	db := d.open(t)
	groups := fx.Options(
		provide(group("main", db, s.set("app", map[string]string{"1_orders.sql": table("orders")}))),
		provide(group("reports", db, s.set("reports", map[string]string{"1_totals.sql": table("totals")}))),
	)

	_, err := s.runCommand(t.Context(), groups, migrate.ProvideRunner("main"))

	require.NoError(t, err)
	assert.Equal(t, []string{"goose_db_version_app", "orders"}, d.tableNames(t))

	_, err = s.runCommand(t.Context(), groups, migrate.ProvideRunner("reports"))

	require.NoError(t, err)
	assert.Equal(t, []string{"goose_db_version_app", "goose_db_version_reports", "orders", "totals"}, d.tableNames(t))
}

func testOneSetInTwoGroups(t *testing.T, s testDB) {
	db := s.newDatabase(t).open(t)
	app := s.set("app", map[string]string{"1_a.sql": table("a")})

	log, err := s.runCommand(t.Context(),
		provide(group("main", db, app)), provide(group("again", db, app)), migrate.ProvideRunner("main", "again"))

	require.NoError(t, err)
	assert.Equal(t, []string{"applying migration: main app 1_a.sql", "migration applied: main app 1_a.sql"},
		fileLines(t, log))
	assert.Equal(t, []string{"applying migration", "migration applied", "up to date"}, log.messages(t))
}

func testTenantsListedFromMain(t *testing.T, s testDB) {
	var r tenants

	tenantDBs := map[string]database{"acme": s.newDatabase(t), "bolt": s.newDatabase(t)}
	mainDB := s.newDatabase(t).open(t)
	list := func(context.Context) ([]migrate.Target, error) {
		var targets []migrate.Target

		for _, name := range query[string](t, mainDB, "SELECT name FROM tenants ORDER BY name") {
			targets = append(targets, r.target(t, name, tenantDBs[name], nil))
		}

		return targets, nil
	}

	err := s.migrator(t, migrate.Params{}).UpAll(t.Context(),
		group("main", mainDB, s.set("app", map[string]string{"1_tenants.sql": up(
			"CREATE TABLE tenants (name VARCHAR(100) NOT NULL PRIMARY KEY);",
			"INSERT INTO tenants (name) VALUES ('acme');",
			"INSERT INTO tenants (name) VALUES ('bolt');",
		)})),
		listing("tenants", list, s.set("tenant", map[string]string{"1_orders.sql": table("orders")})),
	)

	require.NoError(t, err)
	assert.Equal(t, []string{"acme", "bolt"}, r.released)

	for _, d := range tenantDBs {
		assert.Contains(t, d.tableNames(t), "orders")
	}
}

func testGroupTargetFails(t *testing.T, s testDB) {
	var r tenants

	a, b, c, reports := s.newDatabase(t), s.newDatabase(t), s.newDatabase(t), s.newDatabase(t)
	exec(t, b.open(t), createTable("orders"))

	err := s.migrator(t, migrate.Params{}).UpAll(t.Context(),
		listing("tenants",
			listed(r.target(t, "acme", a, nil), r.target(t, "bolt", b, nil), r.target(t, "corp", c, nil)),
			s.set("tenant", map[string]string{"1_orders.sql": table("orders")})),
		group("reports", reports.open(t), s.set("reports", map[string]string{"1_totals.sql": table("totals")})),
	)

	require.ErrorContains(t, err, `group "tenants": database "bolt"`)
	require.ErrorContains(t, err, "groups not run: reports")
	assert.True(t, s.isDriverError(err))
	assert.NotContains(t, err.Error(), "acme")
	assert.NotContains(t, err.Error(), "corp")
	assert.Contains(t, c.tableNames(t), "orders")
	assert.Empty(t, reports.tableNames(t))
}

func testListFails(t *testing.T, s testDB) {
	errUnreachable := errors.New("directory unreachable")
	list := func(context.Context) ([]migrate.Target, error) {
		return []migrate.Target{failing("acme", errors.New("opened"))}, errUnreachable
	}

	err := s.migrator(t, migrate.Params{}).
		UpAll(t.Context(), listing("tenants", list, s.set("tenant", map[string]string{"1_a.sql": table("a")})))

	require.ErrorIs(t, err, errUnreachable)
	require.ErrorContains(t, err, `group "tenants"`)
	assert.NotContains(t, err.Error(), "opened")
}

func testEmptyList(t *testing.T, s testDB) {
	d := s.newDatabase(t)

	err := s.migrator(t, migrate.Params{}).UpAll(t.Context(),
		listing("tenants", listed(), s.set("tenant", map[string]string{"1_a.sql": table("a")})),
		group("main", d.open(t), s.set("app", map[string]string{"1_b.sql": table("b")})),
	)

	require.NoError(t, err)
	assert.Contains(t, d.tableNames(t), "b", "the next group runs")
}

func testGroupFails(t *testing.T, s testDB) {
	d := s.newDatabase(t)
	list := func(context.Context) ([]migrate.Target, error) { return nil, errors.New("listed") }
	tenant := s.set("tenant", map[string]string{"1_c.sql": table("c")})

	err := s.migrator(t, migrate.Params{}).UpAll(t.Context(),
		group("main", d.open(t),
			s.set("outbox", map[string]string{"1_a.sql": up("DROP TABLE missing;")}),
			s.set("app", map[string]string{"1_b.sql": table("b")}),
		),
		listing("tenants", list, tenant),
		listing("archive", list, tenant),
	)

	require.ErrorContains(t, err, `group "main": migrating set "outbox": applying 1_a.sql`)
	require.ErrorContains(t, err, "groups not run: tenants, archive")
	assert.True(t, s.isDriverError(err))
	assert.NotContains(t, err.Error(), "listed")
	assert.Equal(t, []string{"goose_db_version_outbox"}, d.tableNames(t))
}

func testStoppedBetweenGroups(t *testing.T, s testDB) {
	errDeploy := errors.New("deploy cancelled")

	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)

	d := s.newDatabase(t)
	db, stopping := s.stopAfter(t, d, "a", func() { cancel(errDeploy) })
	list := func(context.Context) ([]migrate.Target, error) { return nil, errors.New("listed") }

	err := newMigrator(t, migrate.Settings{Lockers: stopping}, migrate.Params{}).UpAll(ctx,
		group("main", db, s.set("app", map[string]string{"1_a.sql": table("a")})),
		listing("tenants", list, s.set("tenant", map[string]string{"1_b.sql": table("b")})),
	)

	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, errDeploy)
	require.ErrorContains(t, err, "groups not run: tenants")
	assert.NotContains(t, err.Error(), "main")
	assert.NotContains(t, err.Error(), "listed")
	assert.Equal(t, []int64{1}, d.recorded(t, "goose_db_version_app"))
}

func testGroupsObserved(t *testing.T, s testDB) {
	var r tenants

	logger, log := newLog(slog.LevelInfo)
	rec := newTelemetry(t)

	err := s.migrator(t, rec.params(logger)).UpAll(t.Context(),
		group("main", s.newDatabase(t).open(t), s.set("app", map[string]string{"1_a.sql": table("a")})),
		listing("tenants",
			listed(r.target(t, "acme", s.newDatabase(t), nil), failing("bolt", migrate.ErrSkip)),
			s.set("tenant", map[string]string{"1_b.sql": table("b")})),
	)
	require.NoError(t, err)

	var lines []string

	for _, record := range log.records(t) {
		lines = append(lines, fmt.Sprint(record["msg"], ": ", record["group"], " ", record["database"]))
	}

	assert.Equal(t, []string{
		"applying migration: <nil> main",
		"migration applied: <nil> main",
		"applying migration: tenants acme",
		"migration applied: tenants acme",
		"database skipped: tenants bolt",
		"databases migrated: tenants <nil>",
	}, lines)

	var names []any

	for _, span := range rec.spans.Ended() {
		names = append(names, attributes(span)["migrate.database"])
	}

	assert.Equal(t, []any{"main", "acme"}, names)
	assert.Equal(t, map[string]uint64{"app succeeded": 1, "tenant succeeded": 1}, rec.runs(t))
}

// collect builds an app of opts and returns its group main.
func collect(opts ...fx.Option) (*migrate.Group, error) {
	var got *migrate.Group

	app := fx.New(fx.NopLogger, fx.Options(opts...),
		fx.Invoke(fx.Annotate(func(g *migrate.Group) { got = g }, fx.ParamTags(migrate.NameTag("main")))))

	return got, app.Err()
}

func TestProvideGroup(t *testing.T) {
	t.Parallel()

	db, _ := unusedDB(t)

	got, err := collect(
		fx.Supply(fx.Annotate(db, fx.ResultTags(`name:"pool:main"`))),
		migrate.ProvideGroup("main", func(db *sql.DB) migrate.Spec {
			return migrate.Spec{DB: db, Sets: []migrate.Set{set("app")}}
		}, fx.ParamTags(`name:"pool:main"`)),
	)

	require.NoError(t, err)
	assert.Equal(t, "main", got.Name)
	assert.Same(t, db, got.DB)
	require.Len(t, got.Sets, 1)
	assert.Equal(t, "app", got.Sets[0].Name)
}

func TestProvideGroupReturnsItsConstructorsError(t *testing.T) {
	t.Parallel()

	errNoCredentials := errors.New("no credentials")

	_, err := collect(migrate.ProvideGroup("main", func() (migrate.Spec, error) {
		return migrate.Spec{}, errNoCredentials
	}))

	assert.ErrorIs(t, err, errNoCredentials)
}

func TestProvideGroupRefusesBadWiring(t *testing.T) {
	t.Parallel()

	spec := func() migrate.Spec { return migrate.Spec{} }

	_, err := collect(migrate.ProvideGroup("Main", spec))
	require.ErrorIs(t, err, migrate.ErrInvalidName)
	require.ErrorContains(t, err, "Main")

	_, err = collect(migrate.ProvideGroup("main", func() *sql.DB { return nil }))
	require.ErrorIs(t, err, migrate.ErrInvalidBuild)
	require.ErrorContains(t, err, "main")

	_, err = collect(migrate.ProvideGroup("main", spec), migrate.ProvideGroup("main", spec))
	assert.ErrorContains(t, err, "main")
}

// refusal is a list of groups refused before any database is used.
type refusal struct {
	groups []*migrate.Group
	want   error
	texts  []string
}

// refusals returns the lists of groups refused, over db, by why.
func refusals(db *sql.DB) map[string]refusal {
	unversioned := set("app")
	unversioned.Files = named("add_orders.sql")

	mysqlSet := set("audit")
	mysqlSet.Dialect = migrate.MySQL

	sqliteSet := set("app")
	sqliteSet.Dialect = migrate.SQLite

	list := listed(failing("acme", errors.New("opened")))
	both := listing("main", list, set("app"))
	both.DB = db

	return map[string]refusal{
		"a bad file": {
			groups: []*migrate.Group{group("audit", db, set("audit")), group("main", db, unversioned)},
			want:   migrate.ErrInvalidFile,
			texts:  []string{`"main"`, `"app"`, "add_orders.sql"},
		},
		"a bad file for a list": {
			groups: []*migrate.Group{listing("tenants", list, unversioned)},
			want:   migrate.ErrInvalidFile,
			texts:  []string{`"tenants"`, `"app"`, "add_orders.sql"},
		},
		"mixed dialects": {
			groups: []*migrate.Group{group("main", db, set("app"), mysqlSet)},
			want:   migrate.ErrMixedDialects,
			texts:  []string{`"main"`, `"app"`, `"audit"`},
		},
		"one set twice": {
			groups: []*migrate.Group{group("main", db, set("app"), set("app"))},
			want:   migrate.ErrDuplicateSet,
			texts:  []string{`"main"`, `"app"`},
		},
		"a dialect without a lock": {
			groups: []*migrate.Group{group("main", db, sqliteSet)},
			want:   migrate.ErrNoLocker,
			texts:  []string{`"main"`, "sqlite3"},
		},
		"no groups": {want: migrate.ErrNothingToMigrate},
		"a group without sets": {
			groups: []*migrate.Group{group("audit", db, set("audit")), group("main", db)},
			want:   migrate.ErrNothingToMigrate,
			texts:  []string{`"main"`},
		},
		"a group with a database and a list": {
			groups: []*migrate.Group{both},
			want:   migrate.ErrInvalidGroup,
			texts:  []string{`"main"`, "both"},
		},
		"a group with neither a database nor a list": {
			groups: []*migrate.Group{listing("main", nil, set("app"))},
			want:   migrate.ErrInvalidGroup,
			texts:  []string{`"main"`, "neither"},
		},
		"problems in two groups": {
			groups: []*migrate.Group{group("audit", db), group("main", db, unversioned)},
			want:   migrate.ErrNothingToMigrate,
			texts:  []string{`"audit"`, `"main"`, "add_orders.sql"},
		},
	}
}

// requireRefused requires err to be what r is refused with, and used, whether r's database was, to be false.
func (r refusal) requireRefused(t *testing.T, err error, used bool) {
	t.Helper()

	require.ErrorIs(t, err, r.want)

	for _, text := range r.texts {
		require.ErrorContains(t, err, text)
	}

	require.NotContains(t, err.Error(), "opened")
	require.False(t, used)
}

func TestUpAllRefusesAWrongSetupBeforeUsingADatabase(t *testing.T) {
	t.Parallel()

	db, used := unusedDB(t)

	for name, test := range refusals(db) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := newMigrator(t, migrate.Settings{}, migrate.Params{}).UpAll(t.Context(), test.groups...)

			test.requireRefused(t, err, used.Load())
		})
	}
}
