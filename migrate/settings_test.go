package migrate_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/migrate"
)

func TestSettingsLocker(t *testing.T) {
	t.Parallel()

	own := &scriptedLocker{}

	tests := map[string]struct {
		lockers map[migrate.Dialect]migrate.Locker
		dialect migrate.Dialect
		want    migrate.Locker
	}{
		"built-in for Postgres": {dialect: migrate.Postgres, want: migrate.PostgresLocker},
		"built-in for MySQL":    {dialect: migrate.MySQL, want: migrate.MySQLLocker},
		"added": {
			lockers: lockers("mssql", own),
			dialect: "mssql",
			want:    own,
		},
		"replaced": {
			lockers: lockers(migrate.MySQL, own),
			dialect: migrate.MySQL,
			want:    own,
		},
		"built-in beside an added one": {
			lockers: lockers(migrate.SQLite, migrate.NoLock{}),
			dialect: migrate.Postgres,
			want:    migrate.PostgresLocker,
		},
		"opted out": {
			lockers: lockers(migrate.SQLite, migrate.NoLock{}),
			dialect: migrate.SQLite,
			want:    migrate.NoLock{},
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := migrate.SettingsLocker(migrate.Settings{Lockers: test.lockers}, test.dialect)

			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestSettingsWithoutALockerForADialect(t *testing.T) {
	t.Parallel()

	for _, dialect := range []migrate.Dialect{migrate.SQLite, "tidb"} {
		_, err := migrate.SettingsLocker(migrate.Settings{}, dialect)

		require.ErrorIs(t, err, migrate.ErrNoLocker)
		assert.ErrorContains(t, err, string(dialect))
	}
}

func TestSettingsLockWait(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 5*time.Minute, migrate.SettingsLockWait(migrate.Settings{}))
	assert.Equal(t, time.Second, migrate.SettingsLockWait(migrate.Settings{LockWait: time.Second}))
}
