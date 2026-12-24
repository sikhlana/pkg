package migrate

import (
	"log/slog"
	"time"

	"github.com/pressly/goose/v3/lock"
)

// The built-in lockers.
var (
	PostgresLocker Locker = postgresLocker{}
	MySQLLocker    Locker = mysqlLocker{}
)

// CheckSets runs the check of the sets given to one database.
func CheckSets(sets ...Set) error {
	_, err := checkSets(sets)

	return err
}

// NewSessionLocker returns the adapter one run gives goose for l, before the run has started a file, on
// a dialect goose can't look version tables up for.
func NewSessionLocker(l Locker, wait time.Duration, logger *slog.Logger) lock.SessionLocker {
	return &sessionLocker{locker: l, wait: wait, logger: logger, files: &progress{}}
}

// SettingsLocker returns the lock s gives a dialect.
func SettingsLocker(s Settings, d Dialect) (Locker, error) {
	return s.locker(d)
}

// SettingsLockWait returns how long s waits for a lock.
func SettingsLockWait(s Settings) time.Duration {
	return s.lockWait()
}
