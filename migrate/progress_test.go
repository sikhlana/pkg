package migrate_test

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/migrate"
)

// progressSuite is the scenarios of what a run logs.
func progressSuite() map[string]scenario {
	return map[string]scenario{
		"progress is logged":             testProgress,
		"nothing to apply is logged":     testUpToDate,
		"a file's SQL is never logged":   testNoSQLLogged,
		"a file with no statements runs": testEmptyFile,
	}
}

func testProgress(t *testing.T, s testDB) {
	logger, log := newLog(slog.LevelDebug)
	set := s.set("app", map[string]string{"1_a.sql": up(createTable("a"), createTable("b")), "2_c.sql": table("c")})

	_, err := s.migrator(t, migrate.Params{Logger: logger}).Up(t.Context(), s.newDatabase(t).open(t), set)
	require.NoError(t, err)

	records := log.records(t)

	for _, record := range records {
		if record["msg"] == "migration applied" {
			assert.Positive(t, record["duration"])
			delete(record, "duration")
		}
	}

	assert.Equal(t, []map[string]any{
		{"level": "INFO", "msg": "applying migration", "set": "app", "version": 1.0, "file": "1_a.sql"},
		{"level": "INFO", "msg": "migration applied", "set": "app", "version": 1.0, "file": "1_a.sql"},
		{"level": "INFO", "msg": "applying migration", "set": "app", "version": 2.0, "file": "2_c.sql"},
		{"level": "INFO", "msg": "migration applied", "set": "app", "version": 2.0, "file": "2_c.sql"},
	}, records)
}

func testUpToDate(t *testing.T, s testDB) {
	db := s.newDatabase(t).open(t)
	set := s.set("app", map[string]string{"1_a.sql": table("a"), "4_d.sql": table("d")})

	s.up(t, db, set)

	logger, log := newLog(slog.LevelDebug)

	_, err := s.migrator(t, migrate.Params{Logger: logger}).Up(t.Context(), db, set)

	require.NoError(t, err)
	assert.Equal(
		t,
		[]map[string]any{{"level": "INFO", "msg": "up to date", "set": "app", "version": 4.0}},
		log.records(t),
	)
}

func testNoSQLLogged(t *testing.T, s testDB) {
	logger, log := newLog(slog.LevelDebug)
	set := s.set("app", map[string]string{
		"1_a.sql": up(createTable("a"), "INSERT INTO a (id, body) VALUES (1, 'hunter2');"),
	})

	_, err := s.migrator(t, migrate.Params{Logger: logger}).Up(t.Context(), s.newDatabase(t).open(t), set)

	require.NoError(t, err)
	assert.Contains(t, log.String(), "1_a.sql")
	assert.NotContains(t, log.String(), "hunter2")
	assert.NotContains(t, log.String(), "INSERT")
}

func testEmptyFile(t *testing.T, s testDB) {
	logger, log := newLog(slog.LevelInfo)
	set := s.set("app", map[string]string{"1_a.sql": up()})

	res, err := s.migrator(t, migrate.Params{Logger: logger}).Up(t.Context(), s.newDatabase(t).open(t), set)

	require.NoError(t, err)
	assert.Equal(t, []int64{1}, res.Applied)
	assert.Equal(t, []string{"applying migration", "migration applied"}, log.messages(t))
}
