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
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	goosedb "github.com/pressly/goose/v3/database"
	"github.com/pressly/goose/v3/lock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/migrate"
)

// scriptedLocker is a Locker held by someone else until freeAt, or with a zero freeAt until its first try, whose tries
// fail with tryErr, and whose unlocks fail with unlockErr.
type scriptedLocker struct {
	freeAt    time.Time
	tryErr    error
	unlockErr error

	tries    []time.Time
	unlocks  int
	deadline time.Duration
}

// TryLock records the try and answers as the script says.
func (l *scriptedLocker) TryLock(context.Context, *sql.Conn) (bool, error) {
	l.tries = append(l.tries, time.Now())

	return l.tryErr == nil && !time.Now().Before(l.freeAt), l.tryErr
}

// Unlock records the unlock, and how long its context leaves it.
func (l *scriptedLocker) Unlock(ctx context.Context, _ *sql.Conn) error {
	l.unlocks++

	if deadline, ok := ctx.Deadline(); ok {
		l.deadline = time.Until(deadline)
	}

	return l.unlockErr
}

func TestLockTakenAtOnce(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		logger, log := newLog(slog.LevelDebug)
		locker := &scriptedLocker{}
		start := time.Now()

		require.NoError(t, migrate.NewSessionLocker(locker, time.Minute, logger).SessionLock(t.Context(), nil))

		assert.Zero(t, time.Since(start))
		assert.Len(t, locker.tries, 1)
		assert.Empty(t, log.records(t))
	})
}

func TestLockTakenAfterAWait(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		logger, log := newLog(slog.LevelInfo)
		start := time.Now()
		locker := &scriptedLocker{freeAt: start.Add(1200 * time.Millisecond)}

		require.NoError(t, migrate.NewSessionLocker(locker, time.Minute, logger).SessionLock(t.Context(), nil))

		assert.Equal(t, 1500*time.Millisecond, time.Since(start), "it tries every 500ms")
		assert.Len(t, locker.tries, 4)
		assert.Equal(t, []string{"waiting for the migration lock"}, log.messages(t))
	})
}

func TestLockWaitRunsOut(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		logger, _ := newLog(slog.LevelInfo)
		start := time.Now()
		locker := &scriptedLocker{freeAt: start.Add(time.Hour)}

		err := migrate.NewSessionLocker(locker, 1200*time.Millisecond, logger).SessionLock(t.Context(), nil)

		require.ErrorIs(t, err, migrate.ErrLockWait)
		require.ErrorContains(t, err, "1.2s")
		assert.Equal(t, 1200*time.Millisecond, time.Since(start))
		assert.Equal(t, time.Now(), locker.tries[len(locker.tries)-1], "it tries once more as the wait ends")
	})
}

func TestTwoLocksShareOneWait(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		logger, log := newLog(slog.LevelInfo)
		locker := &scriptedLocker{freeAt: time.Now().Add(2 * time.Second)}
		adapter := migrate.NewSessionLocker(locker, 3*time.Second, logger)

		require.NoError(t, adapter.SessionLock(t.Context(), nil))
		require.NoError(t, adapter.SessionUnlock(t.Context(), nil))

		time.Sleep(time.Minute) // Time spent holding or between the locks isn't waiting.

		locker.freeAt = time.Now().Add(time.Hour)
		start := time.Now()

		require.ErrorIs(t, adapter.SessionLock(t.Context(), nil), migrate.ErrLockWait)
		assert.Equal(t, time.Second, time.Since(start), "the second lock waits what the first left")
		assert.Equal(t, []string{"waiting for the migration lock"}, log.messages(t))
	})
}

func TestLockWaitEndsWithItsContext(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		logger, _ := newLog(slog.LevelInfo)
		start := time.Now()
		locker := &scriptedLocker{freeAt: start.Add(time.Hour)}
		errStopped := errors.New("stopped")

		ctx, cancel := context.WithTimeoutCause(t.Context(), 700*time.Millisecond, errStopped)
		defer cancel()

		err := migrate.NewSessionLocker(locker, time.Minute, logger).SessionLock(ctx, nil)

		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.ErrorIs(t, err, errStopped)
		require.NotErrorIs(t, err, migrate.ErrLockWait)
		assert.Equal(t, 700*time.Millisecond, time.Since(start))
	})
}

func TestLockReturnsAFailedTry(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		logger, _ := newLog(slog.LevelInfo)
		errDown := errors.New("connection refused")
		locker := &scriptedLocker{tryErr: errDown}

		err := migrate.NewSessionLocker(locker, time.Minute, logger).SessionLock(t.Context(), nil)

		require.ErrorIs(t, err, errDown)
		require.NotErrorIs(t, err, migrate.ErrLockWait)
		assert.Len(t, locker.tries, 1)
	})
}

func TestUnlock(t *testing.T) {
	t.Parallel()

	logger, log := newLog(slog.LevelDebug)
	locker := &scriptedLocker{}

	require.NoError(t, migrate.NewSessionLocker(locker, time.Minute, logger).SessionUnlock(t.Context(), nil))

	assert.Equal(t, 1, locker.unlocks)
	assert.InDelta(t, 10*time.Second, locker.deadline, float64(time.Second))
	assert.Empty(t, log.records(t))
}

func TestFailedUnlockIsLoggedNotReturned(t *testing.T) {
	t.Parallel()

	logger, log := newLog(slog.LevelDebug)
	locker := &scriptedLocker{unlockErr: errors.New("connection reset")}

	require.NoError(t, migrate.NewSessionLocker(locker, time.Minute, logger).SessionUnlock(t.Context(), nil))

	records := log.records(t)

	require.Len(t, records, 1)
	assert.Equal(t, "WARN", records[0]["level"])
	assert.Equal(t, "connection reset", records[0]["error"])
}

func TestNoLock(t *testing.T) {
	t.Parallel()

	locked, err := migrate.NoLock{}.TryLock(t.Context(), nil)

	require.NoError(t, err)
	assert.True(t, locked)
	assert.NoError(t, migrate.NoLock{}.Unlock(t.Context(), nil))
}

// lockerSuite is the scenarios of the lock a run holds in its database, on the servers that have one built in.
func lockerSuite() map[string]serverScenario {
	return map[string]serverScenario{
		"several runners start together":                 testSeveralRunners,
		"nothing pending while another holds the lock":   testNothingPendingWhileLocked,
		"a lock on one database doesn't hold up another": testLockIsPerDatabase,
		"the process holding the lock dies":              testHolderDies,
		"the lock wait runs out on a new database":       testLockWaitLeavesNothing,
		"the database goes away while waiting":           testDatabaseGoesAway,
		"the session ends before the lock is released":   testSessionEndsBeforeUnlock,
		"a version table created but still empty":        testEmptyVersionTable,
		"a version table left empty":                     testVersionTableLeftEmpty,
		"a version table that can't be checked":          testVersionTableNotChecked,
	}
}

func testSeveralRunners(t *testing.T, s serverDB) {
	d := s.newDatabase(t)
	contents := map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b"), "3_c.sql": table("c")}

	together := func() []int64 {
		ends := make([]func() (migrate.Result, error), 6)

		for i := range ends {
			_, ends[i] = s.startRun(t, d, s.set("app", contents))
		}

		var applied []int64

		for _, end := range ends {
			res, err := end()
			require.NoError(t, err)

			applied = append(applied, res.Applied...)
		}

		slices.Sort(applied)

		return applied
	}

	assert.Equal(t, []int64{1, 2, 3}, together(), "on a new database")

	contents["4_d.sql"] = table("d")
	contents["5_e.sql"] = table("e")

	assert.Equal(t, []int64{4, 5}, together(), "on one with a version table")
	assert.Equal(t, []int64{1, 2, 3, 4, 5}, d.recorded(t, "goose_db_version_app"))
}

func testNothingPendingWhileLocked(t *testing.T, s serverDB) {
	d := s.newDatabase(t)
	set := s.set("app", map[string]string{"1_a.sql": table("a")})

	s.up(t, d.open(t), set)
	s.hold(t, d)

	log, end := s.startRun(t, d, set)
	_, err := end()

	require.NoError(t, err)
	assert.Equal(t, []string{"up to date"}, log.messages(t))
}

func testLockIsPerDatabase(t *testing.T, s serverDB) {
	s.hold(t, s.newDatabase(t))

	log, end := s.startRun(t, s.newDatabase(t), s.set("app", map[string]string{"1_a.sql": table("a")}))
	res, err := end()

	require.NoError(t, err)
	assert.Equal(t, []int64{1}, res.Applied)
	assert.NotContains(t, log.messages(t), "waiting for the migration lock")
}

func testHolderDies(t *testing.T, s serverDB) {
	d := s.newDatabase(t)
	holder := s.hold(t, d)

	var session int64

	require.NoError(t, holder.QueryRowContext(t.Context(), s.session).Scan(&session))

	log, end := s.startRun(t, d, s.set("app", map[string]string{"1_a.sql": table("a")}))
	waiting(t, log)

	exec(t, d.open(t), fmt.Sprintf(s.kill, session))

	res, err := end()

	require.NoError(t, err)
	assert.Equal(t, []int64{1}, res.Applied)
}

func testLockWaitLeavesNothing(t *testing.T, s serverDB) {
	d := s.newDatabase(t)
	s.hold(t, d)

	m := newMigrator(t, migrate.Settings{LockWait: 100 * time.Millisecond}, migrate.Params{})
	res, err := m.Up(t.Context(), d.open(t), s.set("app", map[string]string{"1_a.sql": table("a")}))

	require.ErrorIs(t, err, migrate.ErrLockWait)
	assert.Empty(t, res.Applied)
	assert.Empty(t, d.tableNames(t), "not even a version table")
}

func testDatabaseGoesAway(t *testing.T, s serverDB) {
	d := s.newDatabase(t)
	holder := s.hold(t, d)

	log, end := s.startRun(t, d, s.set("app", map[string]string{"1_a.sql": table("a")}))
	waiting(t, log)

	sessions := query[int64](t, holder, s.others)
	require.Len(t, sessions, 1, "only the waiting run's session")

	_, err := holder.ExecContext(t.Context(), fmt.Sprintf(s.kill, sessions[0]))
	require.NoError(t, err)

	res, err := end()

	require.Error(t, err)
	require.NotErrorIs(t, err, migrate.ErrLockWait)
	assert.Empty(t, res.Applied)
}

// sessionFile is a file that changes the session holding the lock, and whether its run fails.
type sessionFile struct {
	content string
	failed  bool
}

// testSessionChanged runs files, by name, on a pool open returns, which keeps its connection open afterwards as a server's
// does, and expects the lock to be free for another process all the same.
func testSessionChanged(
	t *testing.T,
	s serverDB,
	open func(t *testing.T, d database) *sql.DB,
	files map[string]sessionFile,
) {
	t.Helper()

	for name, file := range files {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			d := s.newDatabase(t)
			logger, log := newLog(slog.LevelWarn)

			_, err := s.migrator(t, migrate.Params{Logger: logger}).
				Up(t.Context(), open(t, d), s.set("app", map[string]string{"1_a.sql": file.content}))

			require.Equal(t, file.failed, err != nil)
			assert.Empty(t, log.records(t), "the lock was released")

			m := newMigrator(t, migrate.Settings{LockWait: 100 * time.Millisecond}, migrate.Params{})
			res, err := m.Up(t.Context(), d.open(t), s.set("other", map[string]string{"1_b.sql": table("b")}))

			require.NoError(t, err)
			assert.Equal(t, []int64{1}, res.Applied)
		})
	}
}

// plainPool opens a pool on d, a Postgres database, with no pgxpool beneath, which would close a connection left inside a
// transaction.
func plainPool(t *testing.T, d database) *sql.DB {
	t.Helper()

	conn, err := d.open(t).Conn(t.Context())
	require.NoError(t, err)

	defer conn.Close()

	var cfg *pgx.ConnConfig

	require.NoError(t, conn.Raw(func(c any) error {
		cfg = c.(*stdlib.Conn).Conn().Config()

		return nil
	}))

	db := stdlib.OpenDB(*cfg)

	t.Cleanup(func() { _ = db.Close() })

	return db
}

func testSessionEndsBeforeUnlock(t *testing.T, s serverDB) {
	d := s.newDatabase(t)
	watch := d.open(t)
	logger, log := newLog(slog.LevelWarn)

	require.NoError(t, watch.PingContext(t.Context()))

	db := d.openHooked(t, &hooks{beforeExec: func(stmt string) error {
		if stmt == "ROLLBACK" {
			for _, session := range query[int64](t, watch, s.others) {
				exec(t, watch, fmt.Sprintf(s.kill, session))
			}
		}

		return nil
	}})

	res, err := s.migrator(t, migrate.Params{Logger: logger}).
		Up(t.Context(), db, s.set("app", map[string]string{"1_a.sql": table("a")}))

	require.NoError(t, err)
	assert.Equal(t, []int64{1}, res.Applied)

	records := log.records(t)

	require.Len(t, records, 1)
	assert.Contains(t, records[0]["msg"], "releasing the migration lock failed")
	assert.Equal(t, "WARN", records[0]["level"])
}

// goose fails a run that takes the lock and finds a version table without its first row, which is how MySQL shows a
// table another run is creating.
func testEmptyVersionTable(t *testing.T, s serverDB) {
	d := s.newDatabase(t)
	holder := s.hold(t, d)

	store, err := goosedb.NewStore(goosedb.Dialect(s.dialect), "goose_db_version_app")
	require.NoError(t, err)
	require.NoError(t, store.CreateVersionTable(t.Context(), holder))

	log, end := s.startRun(t, d, s.set("app", map[string]string{"1_a.sql": table("a")}))
	waiting(t, log)

	require.NoError(t, store.Insert(t.Context(), holder, goosedb.InsertRequest{Version: 0}))
	require.NoError(t, s.builtin.Unlock(t.Context(), holder))

	res, err := end()

	require.NoError(t, err)
	assert.Equal(t, []int64{1}, res.Applied)
}

// A run that ended just after creating the version table leaves it so on MySQL, and goose then refuses every run.
func testVersionTableLeftEmpty(t *testing.T, s serverDB) {
	d := s.newDatabase(t)
	db := d.open(t)

	store, err := goosedb.NewStore(goosedb.Dialect(s.dialect), "goose_db_version_app")
	require.NoError(t, err)
	require.NoError(t, store.CreateVersionTable(t.Context(), db))

	contents := map[string]string{"1_a.sql": table("a")}

	assert.Equal(t, []int64{1}, s.up(t, db, s.set("app", contents)).Applied)

	contents["2_b.sql"] = table("b")

	assert.Equal(t, []int64{2}, s.up(t, db, s.set("app", contents)).Applied)
	assert.Equal(t, []int64{0, 1, 2},
		query[int64](t, d.open(t), "SELECT version_id FROM goose_db_version_app ORDER BY id"), "one first row")
}

// goose doesn't ask for the lock back when taking it fails, so a run that has taken it by then frees it itself.
func testVersionTableNotChecked(t *testing.T, s serverDB) {
	d := s.newDatabase(t)
	contents := map[string]string{"1_a.sql": table("a")}

	s.up(t, d.open(t), s.set("app", contents))

	contents["2_b.sql"] = table("b")
	errLost := errors.New("no route to host")
	db := d.openHooked(t, &hooks{beforeQuery: func(stmt string) error {
		if strings.Contains(strings.ToLower(stmt), "max(version_id)") {
			return errLost
		}

		return nil
	}})

	res, err := s.migrator(t, migrate.Params{}).Up(t.Context(), db, s.set("app", contents))

	require.ErrorIs(t, err, errLost)
	assert.Empty(t, res.Applied)
	assert.NotContains(t, d.tableNames(t), "b", "it fails before a file runs")

	m := newMigrator(t, migrate.Settings{LockWait: 100 * time.Millisecond}, migrate.Params{})
	res, err = m.Up(t.Context(), d.open(t), s.set("app", contents))

	require.NoError(t, err, "the first pool's open connection doesn't hold the lock")
	assert.Equal(t, []int64{2}, res.Applied)
}

// CREATE INDEX CONCURRENTLY waits for every older snapshot, so a run waiting inside a query would hold up the run it
// waits for.
func testConcurrentIndex(t *testing.T, s serverDB) {
	t.Helper()

	d := s.newDatabase(t)
	contents := map[string]string{"1_a.sql": table("a")}

	s.up(t, d.open(t), s.set("app", contents))

	contents["2_index.sql"] = "-- +goose NO TRANSACTION\n" + up("CREATE INDEX CONCURRENTLY a_body ON a (body);")

	// An open transaction that wrote to the table keeps the index waiting until the second run waits too.
	writer, err := d.open(t).BeginTx(t.Context(), nil)
	require.NoError(t, err)

	_, err = writer.ExecContext(t.Context(), "INSERT INTO a (id) VALUES (1)")
	require.NoError(t, err)

	_, endFirst := s.startRun(t, d, s.set("app", contents))
	watch := d.open(t)

	require.Eventually(t, func() bool {
		return len(query[int64](t, watch, "SELECT pid FROM pg_stat_activity WHERE datname = current_database() "+
			"AND state = 'active' AND query LIKE 'CREATE INDEX CONCURRENTLY%'")) == 1
	}, 10*time.Second, 10*time.Millisecond)

	log, endSecond := s.startRun(t, d, s.set("app", contents))
	waiting(t, log)

	require.NoError(t, writer.Commit())

	first, err := endFirst()
	require.NoError(t, err)

	second, err := endSecond()
	require.NoError(t, err)

	assert.Equal(t, []int64{2}, first.Applied)
	assert.Empty(t, second.Applied)
}

func testGooseSessionLocker(t *testing.T, s serverDB) {
	t.Helper()

	d := s.newDatabase(t)

	locker, err := lock.NewPostgresSessionLocker()
	require.NoError(t, err)

	conn, err := d.open(t).Conn(t.Context())
	require.NoError(t, err)

	defer conn.Close()

	require.NoError(t, locker.SessionLock(t.Context(), conn))

	m := newMigrator(t, migrate.Settings{LockWait: time.Millisecond}, migrate.Params{})
	_, err = m.Up(t.Context(), d.open(t), s.set("app", map[string]string{"1_a.sql": table("a")}))

	assert.ErrorIs(t, err, migrate.ErrLockWait)
}
