package migrate

import (
	"cmp"
	"fmt"
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// DefaultLockWait is how long a run waits for its database's lock when [Settings.LockWait] is zero.
const DefaultLockWait = 5 * time.Minute

// Settings is migrate's developer settings. [New] checks them.
type Settings struct {
	// LockWait is how long one run waits for its database's lock before it fails with [ErrLockWait]. It covers waiting
	// alone, where a deadline on the run's context would also cut off a migration that has started. Zero means
	// [DefaultLockWait]; a negative wait fails startup.
	LockWait time.Duration `validate:"gte=0"`

	// Lockers adds a lock for a dialect without a built-in one, or replaces the one built in for [Postgres] or [MySQL].
	// [NoLock] runs a dialect without any. A set whose dialect has no lock is refused with [ErrNoLocker].
	Lockers map[Dialect]Locker
}

// WithSettings supplies s as the app's [Settings], which [Module]'s [Migrator] is built with.
func WithSettings(s Settings) fx.Option {
	return fxwiring.Settings(wiring, s)
}

// AsSettings annotates v, a [Settings] value for fx.Supply or a constructor returning one first for fx.Provide, to
// provide the app's Settings. It panics on anything else, such as a constructor returning a pointer to Settings.
func AsSettings(v any) any {
	return fxwiring.AsSettings[Settings](wiring, v)
}

// check returns every problem with s's validate tags, each under its field path, such as Settings.LockWait.
func (s Settings) check() error {
	return configvalidator.Validate(&struct{ Settings Settings }{s})
}

// lockWait returns how long a run waits for its lock.
func (s Settings) lockWait() time.Duration {
	return cmp.Or(s.LockWait, DefaultLockWait)
}

// locker returns the lock for databases of the dialect d, or [ErrNoLocker].
func (s Settings) locker(d Dialect) (Locker, error) {
	if l := s.Lockers[d]; l != nil {
		return l, nil
	}

	switch d {
	case Postgres:
		return postgresLocker{}, nil
	case MySQL:
		return mysqlLocker{}, nil
	case SQLite:
	}

	return nil, fmt.Errorf("%w: %s: add one to Settings.Lockers, or NoLock to run without", ErrNoLocker, d)
}
