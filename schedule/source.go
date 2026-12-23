package schedule

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"
	"time"
)

// maxKeyLength is the longest entry key, in bytes: with a 64-byte name, it keeps a claim's lock name within lock's
// 200 bytes.
const maxKeyLength = 100

// Source lists an app's scheduled entries, such as per-tenant jobs kept in a database, and runs one by key. The
// [Scheduler] reads it when the runner starts, every [Settings.RefreshInterval] and on [Scheduler.Refresh], and calls
// [Source.Run] at each tick of each entry. Both methods are called concurrently, and a source bounds its own calls:
// a hanging read holds up only its own source, and doesn't hold up [Scheduler.Serve] returning; [Scheduler.Stop]
// waits for it only until its reserve before the stop deadline.
type Source interface {
	// Entries lists the source's entries. An error, or a panic, keeps the entries of the last successful read.
	Entries(ctx context.Context) ([]Entry, error)

	// Run runs the entry key for a tick, which [TickFrom] reads from ctx. It's called at the tick, so it reads the
	// entry afresh: one deleted or disabled since the last read returns nil.
	Run(ctx context.Context, key string) error
}

// Entry is one scheduled item a [Source] lists.
type Entry struct {
	// Key identifies the entry within its source, and is what [Source.Run] is called with: 1 to 100 bytes of letters,
	// digits, "-", "_", "." and ":", such as tenant-7:digest.
	Key string

	// Cron is the entry's schedule: the five standard fields, or a descriptor such as @hourly or @daily.
	Cron string

	// Timezone is the IANA timezone the entry runs in. Empty means its source's, itself UTC by default.
	Timezone string
}

// reader reads one source for the loop, at start, every refresh interval and on request, in a goroutine of its own,
// so parsing and zone loading stay off the loop. It checks only the entries new or changed since its last read, loading
// zones through a cache of its own, so no state is shared between sources or kept at package level.
type reader struct {
	s    *Scheduler
	task *task

	// requests is the one-slot channel [Scheduler.Refresh] signals.
	requests chan struct{}

	// zones caches the timezones the source's entries name. checked holds what checking each entry of the last read
	// gave, by the whole entry, so two entries sharing an invalid key are told apart, and repeated each valid key the
	// last read listed more than once, with its copies, so an entry that hasn't changed is neither checked nor logged
	// again.
	zones    map[string]*time.Location
	checked  map[Entry]checked
	repeated map[string][]Entry
}

// checked is an entry as a read listed it, and what checking it gave: its schedule, or why it's skipped.
type checked struct {
	entry  Entry
	timing timing
	err    error
}

// read is one successful read of a source, checked: its entries that run, by key.
type read struct {
	task    *task
	entries map[string]checked
}

// Validate reports whether a source's entry would be skipped as invalid, alone in its read: an error matching
// [ErrInvalidEntryKey] for its key, [ErrInvalidSchedule] for its cron expression or timezone, or both, joined. An
// empty timezone passes, since the source supplies one. An app calls it before storing an entry, to refuse a bad one
// rather than see it skipped later.
func (e Entry) Validate() error {
	_, err := e.check("", time.Now(), time.LoadLocation)

	return err
}

// check returns e's schedule, in its timezone or def when it names none, loading zones through load, or every
// problem with e's key and schedule, joined.
func (e Entry) check(def string, now time.Time, load zoneLoader) (timing, error) {
	keyErr := checkKey(e.Key)
	t, scheduleErr := checkSchedule(e.Cron, e.Timezone, def, now, load)

	return t, errors.Join(keyErr, scheduleErr)
}

// checkKey returns [ErrInvalidEntryKey] for a key that's empty, longer than maxKeyLength bytes, or holds anything but
// ASCII letters, digits, "-", "_", "." and ":".
func checkKey(key string) error {
	if key == "" || len(key) > maxKeyLength || strings.ContainsFunc(key, func(r rune) bool { return !keyRune(r) }) {
		return fmt.Errorf("%w: %q", ErrInvalidEntryKey, key)
	}

	return nil
}

// keyRune reports whether r may appear in an entry key: lock's name characters.
func keyRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	case r == '-', r == '_', r == '.', r == ':':
		return true
	default:
		return false
	}
}

// newReader returns the reader of the source t.
func newReader(s *Scheduler, t *task) *reader {
	return &reader{
		s:        s,
		task:     t,
		requests: make(chan struct{}, 1),
		zones:    map[string]*time.Location{},
		checked:  map[Entry]checked{},
		repeated: map[string][]Entry{},
	}
}

// serve reads the source at once, then each refresh interval after its last read and whenever a refresh is requested,
// until ctx ends, handing each successful read to the loop through reads. The hand-off also waits on ctx, so a read
// finishing after the loop has returned never blocks.
func (rd *reader) serve(ctx context.Context, reads chan<- read) {
	timer := time.NewTimer(rd.s.interval)
	defer timer.Stop()

	for {
		if r, ok := rd.read(ctx); ok {
			select {
			case reads <- r:
			case <-ctx.Done():
				return
			}
		}

		timer.Reset(rd.s.interval)

		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-rd.requests:
		}
	}
}

// read reads and checks the source's entries, reporting false when the read failed or panicked, which is logged at
// error and counted unless ctx ended, as the app stopping. An entry is skipped when its key or schedule is refused, or
// when its valid key is listed more than once, every copy then; an invalid key is reported as one however often it
// repeats. A skipped entry is logged at warn when it first appears or changes, and the number skipped is recorded.
func (rd *reader) read(ctx context.Context) (read, bool) {
	entries, stack, err := rd.list(ctx)
	if err != nil {
		if ctx.Err() == nil {
			rd.fail(ctx, err, stack)
		}

		return read{}, false
	}

	now := rd.s.now()
	counts := make(map[string]int, len(entries))

	// Only valid keys count as repeats, so two entries with an empty key are each reported as an invalid key.
	for _, e := range entries {
		if checkKey(e.Key) == nil {
			counts[e.Key]++
		}
	}

	checkedNow := make(map[Entry]checked, len(entries))
	repeated := map[string][]Entry{}
	runs := make(map[string]checked, len(entries))

	for _, e := range entries {
		if counts[e.Key] > 1 {
			repeated[e.Key] = append(repeated[e.Key], e)

			continue
		}

		c := rd.lookup(ctx, e, checkedNow, now)
		checkedNow[e] = c

		if c.err == nil {
			runs[e.Key] = c
		}
	}

	rd.skipRepeated(ctx, repeated)
	rd.checked, rd.repeated = checkedNow, repeated
	rd.s.instr.skip(ctx, rd.task.name, len(entries)-len(runs))

	return read{task: rd.task, entries: runs}, true
}

// lookup returns what checking the entry e gives: the last read's result, or this read's for an identical copy, so
// identical copies of a new bad entry are checked and logged once, or a fresh check.
func (rd *reader) lookup(ctx context.Context, e Entry, checkedNow map[Entry]checked, now time.Time) checked {
	if c, ok := rd.checked[e]; ok {
		return c
	}

	if c, ok := checkedNow[e]; ok {
		return c
	}

	return rd.check(ctx, e, now)
}

// skipRepeated logs the copies of each key repeated, by key, that the last read didn't list the same way, each with
// [ErrDuplicateEntryKey]. The copies are sorted first, so copies listed in another order, as by a query without ORDER
// BY, aren't taken for a change.
func (rd *reader) skipRepeated(ctx context.Context, repeated map[string][]Entry) {
	for key, copies := range repeated {
		slices.SortFunc(copies, func(a, b Entry) int {
			return cmp.Or(cmp.Compare(a.Cron, b.Cron), cmp.Compare(a.Timezone, b.Timezone))
		})

		if slices.Equal(rd.repeated[key], copies) {
			continue
		}

		for _, e := range copies {
			rd.skip(ctx, e, fmt.Errorf("%w: %q", ErrDuplicateEntryKey, key))
		}
	}
}

// list calls the source's Entries, recovering a panic into an error wrapping [ErrPanicked], with its stack.
func (rd *reader) list(ctx context.Context) ([]Entry, []byte, error) {
	var (
		entries []Entry
		stack   []byte
		err     error
	)

	func() {
		defer func() {
			if v := recover(); v != nil {
				stack, err = debug.Stack(), fmt.Errorf("%w: %v", ErrPanicked, v)
			}
		}()

		entries, err = rd.task.source.Entries(ctx)
	}()

	return entries, stack, err
}

// check checks the entry e, as [Entry.Validate] does but in the source's zone when it names none, logging it when
// it's refused.
func (rd *reader) check(ctx context.Context, e Entry, now time.Time) checked {
	t, err := e.check(rd.task.timing.loc.String(), now, rd.zone)
	if err != nil {
		rd.skip(ctx, e, err)
	}

	return checked{entry: e, timing: t, err: err}
}

// zone loads the timezone name, through the reader's cache.
func (rd *reader) zone(name string) (*time.Location, error) {
	if loc, ok := rd.zones[name]; ok {
		return loc, nil
	}

	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, err
	}

	rd.zones[name] = loc

	return loc, nil
}

// skip logs the entry e skipped with err.
func (rd *reader) skip(ctx context.Context, e Entry, err error) {
	rd.s.logger.LogAttrs(ctx, slog.LevelWarn, "schedule entry skipped",
		slog.String("job", rd.task.name), slog.String("key", e.Key), slog.String("cron", e.Cron),
		slog.String("timezone", e.Timezone), slog.Any("error", err))
}

// fail logs and counts a read of the source that failed with err, or panicked with stack.
func (rd *reader) fail(ctx context.Context, err error, stack []byte) {
	attrs := []slog.Attr{slog.String("job", rd.task.name), slog.Any("error", err)}

	if stack != nil {
		attrs = append(attrs, slog.String("stack", string(stack)))
	}

	rd.s.logger.LogAttrs(ctx, slog.LevelError, "schedule source read failed", attrs...)
	rd.s.instr.failRead(ctx, rd.task.name)
}
