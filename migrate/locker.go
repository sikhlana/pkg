package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/pressly/goose/v3/database"
	"github.com/pressly/goose/v3/lock"
)

const (
	// lockInterval is the time between tries for a lock someone else holds.
	lockInterval = 500 * time.Millisecond

	// endTimeout bounds each thing a run does as it ends, its context's end or not: releasing the lock, and reading back
	// the versions it applied.
	endTimeout = 10 * time.Second
)

// Locker is a lock held in the database being migrated, so one run at a time applies files there. It's tied to one
// connection, which a run keeps from the lock to the unlock, so a lock the database frees when a session ends needs no
// expiry. Implementations are safe for concurrent use.
type Locker interface {
	// TryLock takes the lock on conn and reports whether it did, returning false at once when another run holds it. It
	// doesn't wait: a session blocked in a query holds a snapshot on Postgres, which CREATE INDEX CONCURRENTLY in the
	// run it waits for would wait on in turn. An error means the lock couldn't be asked for, and ends the run.
	TryLock(ctx context.Context, conn *sql.Conn) (bool, error)

	// Unlock releases the lock TryLock took on conn, whatever the run's files have done to the session since, other than
	// leaving a transaction open, which the run has rolled back. A failure is logged, and doesn't fail the run. conn then
	// goes back to the app's pool unless it's broken, so a lock left on it
	// holds up every other run on the database until the pool closes it.
	Unlock(ctx context.Context, conn *sql.Conn) error
}

// NoLock is a [Locker] that locks nothing. Give it to [Settings.Lockers] for a dialect without a built-in lock, such as
// [SQLite], whose databases can do without one: two runs at the same moment with the same files to apply get in each
// other's way, and the one that fails has to be run again.
type NoLock struct{}

// TryLock reports true.
func (NoLock) TryLock(context.Context, *sql.Conn) (bool, error) {
	return true, nil
}

// Unlock does nothing.
func (NoLock) Unlock(context.Context, *sql.Conn) error {
	return nil
}

// postgresLocker is a session-level advisory lock, on the ID goose's own session locker uses, so a run through goose's
// API with that locker is excluded too. Postgres keeps advisory locks per database.
type postgresLocker struct{}

// TryLock takes the advisory lock.
func (postgresLocker) TryLock(ctx context.Context, conn *sql.Conn) (bool, error) {
	return query(ctx, conn, "SELECT pg_try_advisory_lock($1)", lock.DefaultLockID)
}

// Unlock releases the advisory lock.
func (postgresLocker) Unlock(ctx context.Context, conn *sql.Conn) error {
	return released(query(ctx, conn, "SELECT pg_advisory_unlock($1)", lock.DefaultLockID))
}

// mysqlLocker is a user-level lock named for the connection's database. MySQL's locks are the whole server's and their
// names at most 64 characters, as long as a database's name can be on its own, so it's hashed.
type mysqlLocker struct{}

// TryLock takes the user-level lock.
func (mysqlLocker) TryLock(ctx context.Context, conn *sql.Conn) (bool, error) {
	return query(ctx, conn, "SELECT GET_LOCK(CONCAT('migrate:', SHA1(DATABASE())), 0)")
}

// Unlock releases every user-level lock the session holds. The lock's name can't be worked out again: a file that ran
// USE has changed the database it's made from.
func (mysqlLocker) Unlock(ctx context.Context, conn *sql.Conn) error {
	return released(query(ctx, conn, "SELECT RELEASE_ALL_LOCKS() > 0"))
}

// query returns the one boolean stmt selects on conn.
func query(ctx context.Context, conn *sql.Conn, stmt string, args ...any) (bool, error) {
	var ok bool

	err := conn.QueryRowContext(ctx, stmt, args...).Scan(&ok)

	return ok, err
}

// released returns err, or an error when a release found no lock.
func released(ok bool, err error) error {
	if err == nil && !ok {
		return errors.New("the session doesn't hold it")
	}

	return err
}

// sessionLocker is the [lock.SessionLocker] one run gives goose: a [Locker] tried until it's free. A set's first run on
// a database locks twice, so the time spent waiting adds up across locks, and waiting is logged once. goose calls it
// from one goroutine.
type sessionLocker struct {
	locker Locker
	wait   time.Duration
	logger *slog.Logger

	// store is goose's access to the set's version table.
	store database.Store

	// files is what the run has applied.
	files *progress

	waited time.Duration
	logged bool
}

// SessionLock takes the lock, then repairs a version table an earlier run left without its first row. goose doesn't ask
// for the lock back when this fails, so it's released here.
func (l *sessionLocker) SessionLock(ctx context.Context, conn *sql.Conn) error {
	if err := l.take(ctx, conn); err != nil {
		return err
	}

	if err := (history{db: conn, store: l.store}).repair(ctx); err != nil {
		_ = l.SessionUnlock(context.WithoutCancel(ctx), conn) // It logs its own failure, and returns none.

		return fmt.Errorf("checking the version table: %w", err)
	}

	return nil
}

// take tries the lock until it's taken, the run's wait runs out ([ErrLockWait]) or ctx ends. An error from the [Locker]
// ends it at once.
func (l *sessionLocker) take(ctx context.Context, conn *sql.Conn) error {
	start, before := time.Now(), l.waited

	for {
		locked, err := l.locker.TryLock(ctx, conn)
		l.waited = before + time.Since(start)

		switch {
		case err != nil:
			return fmt.Errorf("taking the migration lock: %w", err)
		case locked:
			return nil
		case l.waited >= l.wait:
			return fmt.Errorf("%w: %s", ErrLockWait, l.wait)
		}

		if !l.logged {
			l.logged = true
			l.logger.LogAttrs(ctx, slog.LevelInfo, "waiting for the migration lock", slog.Duration("lock_wait", l.wait))
		}

		select {
		case <-time.After(min(lockInterval, l.wait-l.waited)):
		case <-ctx.Done():
			return fmt.Errorf("waiting for the migration lock: %w", endedError(ctx))
		}
	}
}

// SessionUnlock ends a transaction the run's files left open, then releases the lock. The connection goes back to the
// app's pool, where an open transaction would swallow the app's own writes, and Postgres refuses the unlock inside a
// failed one. A run that started no file has none to end, and Postgres would log a warning for asking.
//
// A failure is logged, not returned, since the run's files are applied by then. The lock then ends with its session, at
// once when the failure broke the connection, but a healthy one keeps it in the app's pool.
func (l *sessionLocker) SessionUnlock(ctx context.Context, conn *sql.Conn) error {
	ctx, cancel := context.WithTimeout(ctx, endTimeout)
	defer cancel()

	if l.files.started != 0 {
		// There's usually nothing to end, which some databases call an error. A lost connection fails the unlock too.
		_, _ = conn.ExecContext(ctx, "ROLLBACK")
	}

	if err := l.locker.Unlock(ctx, conn); err != nil {
		l.logger.LogAttrs(
			ctx,
			slog.LevelWarn,
			"releasing the migration lock failed, so it's held until its connection closes",
			slog.Any("error", err),
		)
	}

	return nil
}

// endedError returns the error of ctx, which has ended, matching its cause too.
func endedError(ctx context.Context) error {
	err, cause := ctx.Err(), context.Cause(ctx)

	if errors.Is(cause, err) {
		return cause
	}

	return fmt.Errorf("%w: %w", err, cause)
}
