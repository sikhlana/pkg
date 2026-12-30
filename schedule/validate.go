package schedule

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

// zoneLoader loads an IANA timezone by name, as [time.LoadLocation] does.
type zoneLoader func(name string) (*time.Location, error)

// searchYears is how many years ahead a schedule's next tick is looked for, as robfig's Next does.
const searchYears = 5

// fallWindow is how far before a clock time firstOccurrence looks for a fall in its zone's UTC offset, which brings a
// clock time round again. It's the largest fall in current zone data, Antarctica/Troll's two hours from +02 to +00.
const fallWindow = 2 * time.Hour

// timing is a checked schedule: a cron expression's schedule, with its Location set to UTC, and the zone it runs in.
type timing struct {
	spec *cron.SpecSchedule
	loc  *time.Location
}

// checkSchedule checks the cron expression expr, as parseSchedule does, in the timezone tz, def when tz is empty, or
// UTC when both are, loading named zones through load, and returns its schedule in that zone. Every failure matches
// [ErrInvalidSchedule]: parseSchedule's, a refused or unknown timezone, and an expression with no tick within
// searchYears after now.
func checkSchedule(expr, tz, def string, now time.Time, load zoneLoader) (timing, error) {
	spec, err := parseSchedule(expr)
	if err != nil {
		return timing{}, err
	}

	t, err := resolveZone(cmp.Or(tz, def), load)
	if err != nil {
		return timing{}, err
	}

	// next hands the schedule clock times read as UTC. The parser stored time.Local, which would read them in the host's.
	spec.Location = time.UTC
	t.spec = spec

	if t.next(now).IsZero() {
		return timing{}, fmt.Errorf("%w: %q never fires", ErrInvalidSchedule, expr)
	}

	return t, nil
}

// parseSchedule parses the cron expression expr, checking what needs no timezone, so a job declared in package init,
// before time/tzdata registers its zone data, can be checked then. Every failure matches [ErrInvalidSchedule]: a TZ= or
// CRON_TZ= prefix, which robfig's parser would panic on without a space after it; an expression the parser refuses;
// and @every, whose ticks count from each process's start.
func parseSchedule(expr string) (*cron.SpecSchedule, error) {
	if strings.HasPrefix(expr, "TZ=") || strings.HasPrefix(expr, "CRON_TZ=") {
		return nil, fmt.Errorf("%w: %q: give the timezone separately, not as a TZ= or CRON_TZ= prefix",
			ErrInvalidSchedule, expr)
	}

	parsed, err := cron.ParseStandard(expr)
	if err != nil {
		return nil, fmt.Errorf("%w: %q: %w", ErrInvalidSchedule, expr, err)
	}

	spec, ok := parsed.(*cron.SpecSchedule)

	if !ok {
		return nil, fmt.Errorf("%w: %q: @every ticks from each process's start, so replicas never agree on a tick",
			ErrInvalidSchedule, expr)
	}

	return spec, nil
}

// resolveZone returns a timing with no schedule, in the timezone name: UTC when it's empty, refused when it's Local,
// so the host's zone never applies, and loaded through load otherwise. A failure matches [ErrInvalidSchedule].
func resolveZone(name string, load zoneLoader) (timing, error) {
	var loc *time.Location

	switch name {
	case "":
		loc = time.UTC
	case "Local":
		return timing{}, fmt.Errorf(
			"%w: timezone %q: name an IANA timezone, never the host's",
			ErrInvalidSchedule,
			name,
		)
	default:
		var err error

		loc, err = load(name)
		if err != nil {
			return timing{}, fmt.Errorf("%w: timezone %q: %w", ErrInvalidSchedule, name, err)
		}
	}

	return timing{loc: loc}, nil
}

// next returns the schedule's first tick after now, in its zone, or the zero time when none comes within searchYears.
// It searches the zone's clock times read as UTC, which never jump: in the zone itself, robfig loses track of the day
// where midnight is skipped. A clock time daylight saving skips has no tick, and one it repeats has its first
// occurrence's alone.
func (t timing) next(now time.Time) time.Time {
	now = now.In(t.loc)
	last := now.Year() + searchYears

	for clock := t.spec.Next(clockIn(now, time.UTC)); !clock.IsZero() && clock.Year() <= last; clock = t.spec.Next(clock) {
		tick := firstOccurrence(clockIn(clock, t.loc))

		if tick.After(now) && clockIn(tick, time.UTC).Equal(clock) {
			return tick
		}
	}

	return time.Time{}
}

// clockIn returns when a clock in loc shows the date and time t shows in its own zone, either occurrence of a clock time
// loc repeats. For a clock time loc skips, it's an instant showing another.
func clockIn(t time.Time, loc *time.Location) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), loc)
}

// firstOccurrence returns the first instant tick's clock time occurred in its zone: an earlier instant when the zone's
// UTC offset fell within fallWindow before tick and the clock time read the same before the fall, and tick otherwise.
func firstOccurrence(tick time.Time) time.Time {
	_, at := tick.Zone()
	_, before := tick.Add(-fallWindow).Zone()

	if fall := before - at; fall > 0 {
		earlier := tick.Add(-time.Duration(fall) * time.Second)

		if earlier.Format(time.DateTime) == tick.Format(time.DateTime) {
			return earlier
		}
	}

	return tick
}
