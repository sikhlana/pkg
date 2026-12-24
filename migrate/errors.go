package migrate

import (
	"errors"
	"fmt"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrInvalidName is matched by the error of a [Set]'s or a [Group]'s name that's empty or holds a character other than
	// a lowercase letter, a digit, "-" or "_", or of a set's name longer than 46 bytes. The error carries the name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrInvalidBuild fails startup for a [ProvideGroup] constructor that isn't a func returning a [Spec], optionally
	// followed by an error. The error names the group and the types.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild

	// ErrUnknownGroup fails startup for a name given to [ProvideRunner] or [ProvideStartHook] that no [ProvideGroup]
	// defined. The error carries the name and the groups defined.
	ErrUnknownGroup = errors.New("unknown group")

	// ErrInvalidGroup is matched by the error of a [Group] with both a DB and Targets, or neither. The error carries the
	// group's name.
	ErrInvalidGroup = errors.New("invalid group")

	// ErrInvalidFile is matched by the error of a set holding a file its author would expect to run and goose wouldn't:
	// a .sql file with no version, or in a subfolder, or a .go file with a version that isn't a test. The error carries
	// the set's name and the file's path.
	ErrInvalidFile = errors.New("invalid migration file")

	// ErrDuplicateVersion is matched by the error of a set holding two files with one version. The error carries the
	// set's name, the version and the files.
	ErrDuplicateVersion = errors.New("duplicate migration version")

	// ErrNoMigrations is matched by the error of a set with no migration files, whether its folder is empty or missing,
	// or its Files is nil. The error carries the set's name.
	ErrNoMigrations = errors.New("no migrations")

	// ErrInvalidTable is matched by the error of a [Set]'s Table that's longer than 63 bytes, starts with a digit, or
	// holds a character other than a lowercase letter, a digit or "_". The error carries the set's name and the table.
	ErrInvalidTable = errors.New("invalid version table")

	// ErrUnknownDialect is matched by the error of a set whose dialect goose doesn't know, or that has none. The error
	// carries the set's name and the dialect.
	ErrUnknownDialect = errors.New("unknown dialect")

	// ErrDuplicateSet is matched by the error of two sets given to one database with one name or one version table, such
	// as a-b and a_b, whose derived tables are the same. The error carries both names.
	ErrDuplicateSet = errors.New("duplicate set")

	// ErrMixedDialects is matched by the error of two sets given to one database with different dialects. The error
	// carries both names and dialects.
	ErrMixedDialects = errors.New("mixed dialects")

	// ErrNoLocker is matched by the error of a set whose dialect has no built-in lock and none in [Settings.Lockers]. The
	// error carries the dialect.
	ErrNoLocker = errors.New("no locker")

	// ErrNotCommitted is matched by the [*MigrationError] of a file that begins a transaction of its own and never commits
	// it. The version goose recorded for it was inside that transaction, so both are rolled back when the run ends.
	ErrNotCommitted = errors.New("the file left its own transaction open")

	// ErrLockWait is matched by the error of a run that gave up waiting for its database's lock, having applied nothing.
	// The error carries how long it waited.
	ErrLockWait = errors.New("lock wait ran out")

	// ErrSkip is what an [OpenFunc] returns, wrapped or not, for a database to leave out, such as a tenant not provisioned
	// yet. It counts as skipped rather than failed.
	ErrSkip = errors.New("skipped")

	// ErrNothingToMigrate is matched by the error of a [Group], or a call of [Migrator.UpEach], without sets, of
	// [Migrator.UpAll] without groups, and of [ProvideRunner] or [ProvideStartHook] without names.
	ErrNothingToMigrate = errors.New("nothing to migrate")
)

// MigrationError is the error of a run whose file failed: the set, the file and what the database said. It matches that
// error, so a driver's own error type is still found with [errors.AsType]. Its text can quote the file's SQL and the
// values the database repeats.
type MigrationError struct {
	// Set is the set's name.
	Set string

	// File is the name of the file that failed.
	File string

	// Version is the file's version, which the database hasn't recorded.
	Version int64

	// Err is what applying the file failed with.
	Err error
}

// Error returns the set and the file, followed by the error.
func (e *MigrationError) Error() string {
	return fmt.Sprintf("migrating set %q: applying %s: %v", e.Set, e.File, e.Err)
}

// Unwrap returns the error applying the file failed with.
func (e *MigrationError) Unwrap() error {
	return e.Err
}
