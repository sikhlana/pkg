package schedule

import (
	"errors"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrInvalidName fails startup for a job or source name that's empty, longer than 64 bytes, or holds a character
	// other than a lowercase letter, a digit, "-" or "_". The error carries the name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrInvalidSchedule fails startup for a job whose cron expression or timezone is refused, and is what
	// [Entry.Validate] returns for an entry's: a malformed expression, @every, a TZ= or CRON_TZ= prefix, one that can
	// never fire, the timezone Local, or one that doesn't load. A source's entry it matches is skipped. The error
	// carries the expression or the timezone, and the job's name when a job's.
	ErrInvalidSchedule = errors.New("invalid schedule")

	// ErrInvalidEntryKey is what [Entry.Validate] returns for a key that's empty, longer than 100 bytes, or holds a
	// character other than a letter, a digit, "-", "_", "." or ":". A source's entry it matches is skipped. The error
	// carries the key.
	ErrInvalidEntryKey = errors.New("invalid entry key")

	// ErrNothingToRun fails startup for a job with no function, or a source with no [Source], such as a
	// [ProvideSource] constructor that returned nil. A Source that's a nil pointer, func, map, slice or channel inside
	// the interface counts as none. The error carries the name.
	ErrNothingToRun = errors.New("nothing to run")

	// ErrDuplicateJob fails startup for a name registered twice, whether as jobs, sources or one of each. The error
	// carries the name.
	ErrDuplicateJob = errors.New("duplicate job name")

	// ErrDuplicateEntryKey is the error a source's entries are skipped with when their valid key appears more than once
	// in one read: every copy is skipped. An invalid key that repeats is reported as [ErrInvalidEntryKey] instead. The
	// error carries the key.
	ErrDuplicateEntryKey = errors.New("duplicate entry key")

	// ErrLate is the error a tick skipped as late is logged with: it started at or after its job's or entry's following
	// tick, its claim didn't land by then, or its run lock came only then, so it didn't run. The error carries the
	// following tick.
	ErrLate = errors.New("late tick")

	// ErrExited is the error a run whose function exited without returning, through [runtime.Goexit] as t.FailNow
	// does, fails with.
	ErrExited = errors.New("exited without returning")

	// ErrPanicked is matched by the error a run that panicked, or a source read that panicked, is logged with. The
	// error carries the panic's value.
	ErrPanicked = errors.New("panicked")
)
