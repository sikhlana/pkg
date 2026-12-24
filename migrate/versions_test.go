package migrate_test

import (
	"testing"

	goosedb "github.com/pressly/goose/v3/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/migrate"
)

// versionsSuite is the scenarios of Migrator.Versions.
func versionsSuite() map[string]scenario {
	return map[string]scenario{
		"versions of a migrated database":           testVersions,
		"versions of a database ahead of the code":  testVersionsAhead,
		"versions of a version table without a row": testVersionsWithoutRows,
	}
}

func testVersions(t *testing.T, s testDB) {
	db := s.newDatabase(t).open(t)
	m := s.migrator(t, migrate.Params{})
	contents := map[string]string{"1_a.sql": table("a"), "3_c.sql": table("c")}

	s.up(t, db, s.set("app", contents))

	got, err := m.Versions(t.Context(), db, s.set("app", contents))
	require.NoError(t, err)
	assert.Equal(t, migrate.Versions{Current: 3, Head: 3}, got)

	contents["4_d.sql"] = table("d")

	got, err = m.Versions(t.Context(), db, s.set("app", contents))
	require.NoError(t, err)
	assert.Equal(t, migrate.Versions{Current: 3, Head: 4}, got)
}

func testVersionsAhead(t *testing.T, s testDB) {
	db := s.newDatabase(t).open(t)

	s.up(t, db, s.set("app", map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b")}))

	got, err := s.migrator(t, migrate.Params{}).
		Versions(t.Context(), db, s.set("app", map[string]string{"1_a.sql": table("a")}))

	require.NoError(t, err)
	assert.Equal(t, migrate.Versions{Current: 2, Head: 1}, got)
}

func testVersionsWithoutRows(t *testing.T, s testDB) {
	db := s.newDatabase(t).open(t)

	store, err := goosedb.NewStore(goosedb.Dialect(s.dialect), "goose_db_version_app")
	require.NoError(t, err)
	require.NoError(t, store.CreateVersionTable(t.Context(), db))

	got, err := s.migrator(t, migrate.Params{}).
		Versions(t.Context(), db, s.set("app", map[string]string{"1_a.sql": table("a")}))

	require.NoError(t, err)
	assert.Equal(t, migrate.Versions{Head: 1}, got)
}

func testVersionsNeverMigrated(t *testing.T, s serverDB) {
	d := s.newDatabase(t)

	s.hold(t, d) // Reading doesn't wait for the lock.

	got, err := s.migrator(t, migrate.Params{}).
		Versions(t.Context(), d.open(t), s.set("app", map[string]string{"1_a.sql": table("a"), "4_d.sql": table("d")}))

	require.NoError(t, err)
	assert.Equal(t, migrate.Versions{Head: 4}, got)
	assert.Empty(t, d.tableNames(t))
}

func testVersionsWithoutTableLookup(t *testing.T, s testDB) {
	t.Helper()

	d := s.newDatabase(t)

	_, err := s.migrator(t, migrate.Params{}).
		Versions(t.Context(), d.open(t), s.set("app", map[string]string{"1_a.sql": table("a")}))

	require.Error(t, err)
	assert.True(t, s.isDriverError(err))
	require.ErrorContains(t, err, `"app"`)
	assert.Empty(t, d.tableNames(t))
}

func TestVersionsRefusesASetBeforeUsingTheDatabase(t *testing.T) {
	t.Parallel()

	db, used := unusedDB(t)
	unversioned := set("app")
	unversioned.Files = named("add_orders.sql")

	_, err := newMigrator(t, migrate.Settings{}, migrate.Params{}).Versions(t.Context(), db, unversioned)

	require.ErrorIs(t, err, migrate.ErrInvalidFile)
	assert.False(t, used.Load())
}
