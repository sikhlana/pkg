package migrate_test

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/migrate"
)

// databasesParams collects a test app's databases.
type databasesParams struct {
	fx.In

	Databases []migrate.Database `group:"migrate:database"`
}

// collect builds an app of opts and returns its databases.
func collect(opts ...fx.Option) ([]migrate.Database, error) {
	var got databasesParams

	app := fx.New(fx.NopLogger, fx.Options(opts...), fx.Invoke(func(p databasesParams) { got = p }))

	return got.Databases, app.Err()
}

func TestProvideDatabase(t *testing.T) {
	t.Parallel()

	db, _ := unusedDB(t)

	got, err := collect(
		fx.Supply(fx.Annotate(db, fx.ResultTags(`name:"pool:main"`))),
		migrate.ProvideDatabase("main", func(db *sql.DB) migrate.Spec {
			return migrate.Spec{DB: db, Sets: []migrate.Set{set("app")}}
		}, fx.ParamTags(`name:"pool:main"`)),
	)

	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "main", got[0].Name)
	assert.Same(t, db, got[0].DB)
	assert.Equal(t, "app", got[0].Sets[0].Name)
}

func TestProvideDatabaseReturnsItsConstructorsError(t *testing.T) {
	t.Parallel()

	errNoCredentials := errors.New("no credentials")

	_, err := collect(migrate.ProvideDatabase("main", func() (migrate.Spec, error) {
		return migrate.Spec{}, errNoCredentials
	}))

	assert.ErrorIs(t, err, errNoCredentials)
}

func TestProvideDatabaseRefusesBadWiring(t *testing.T) {
	t.Parallel()

	spec := func() migrate.Spec { return migrate.Spec{} }

	_, err := collect(migrate.ProvideDatabase("Main", spec))
	require.ErrorIs(t, err, migrate.ErrInvalidName)
	require.ErrorContains(t, err, "Main")

	_, err = collect(migrate.ProvideDatabase("main", func() *sql.DB { return nil }))
	require.ErrorIs(t, err, migrate.ErrInvalidBuild)
	require.ErrorContains(t, err, "main")

	_, err = collect(migrate.ProvideDatabase("main", spec), migrate.ProvideDatabase("main", spec))
	assert.ErrorContains(t, err, "main")
}

// refusal is a list of databases a command refuses before it uses any of them.
type refusal struct {
	databases map[string][]migrate.Set
	want      error
	texts     []string
}

// refusals returns the lists of databases refused, by why.
func refusals() map[string]refusal {
	unversioned := set("app")
	unversioned.Files = named("add_orders.sql")

	mysqlSet := set("audit")
	mysqlSet.Dialect = migrate.MySQL

	sqliteSet := set("app")
	sqliteSet.Dialect = migrate.SQLite

	return map[string]refusal{
		"a bad file": {
			databases: map[string][]migrate.Set{"audit": {set("audit")}, "main": {unversioned}},
			want:      migrate.ErrInvalidFile,
			texts:     []string{`"main"`, `"app"`, "add_orders.sql"},
		},
		"mixed dialects": {
			databases: map[string][]migrate.Set{"main": {set("app"), mysqlSet}},
			want:      migrate.ErrMixedDialects,
			texts:     []string{`"main"`, `"app"`, `"audit"`},
		},
		"one set twice": {
			databases: map[string][]migrate.Set{"main": {set("app"), set("app")}},
			want:      migrate.ErrDuplicateSet,
			texts:     []string{`"main"`, `"app"`},
		},
		"a dialect without a lock": {
			databases: map[string][]migrate.Set{"main": {sqliteSet}},
			want:      migrate.ErrNoLocker,
			texts:     []string{`"main"`, "sqlite3"},
		},
		"no databases": {want: migrate.ErrNothingToMigrate},
		"a database without sets": {
			databases: map[string][]migrate.Set{"audit": {set("audit")}, "main": nil},
			want:      migrate.ErrNothingToMigrate,
			texts:     []string{`"main"`},
		},
		"problems in two databases": {
			databases: map[string][]migrate.Set{"audit": nil, "main": {unversioned}},
			want:      migrate.ErrNothingToMigrate,
			texts:     []string{`"audit"`, `"main"`, "add_orders.sql"},
		},
	}
}

func TestUpAllRefusesAWrongSetupBeforeUsingADatabase(t *testing.T) {
	t.Parallel()

	for name, test := range refusals() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			db, used := unusedDB(t)

			var databases []migrate.Database

			for name, sets := range test.databases {
				databases = append(databases, migrate.Database{Name: name, DB: db, Sets: sets})
			}

			err := newMigrator(t, migrate.Settings{}, migrate.Params{}).UpAll(t.Context(), databases)

			require.ErrorIs(t, err, test.want)

			for _, text := range test.texts {
				require.ErrorContains(t, err, text)
			}

			assert.False(t, used.Load())
		})
	}
}
