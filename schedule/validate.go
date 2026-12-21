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

// timing is a checked schedule: a cron expression's schedule, with its Location set to the zone it runs in.
type timing struct {
	spec *cron.SpecSchedule
	loc  *time.Location
}

// checkSchedule checks the cron expression expr, as parseSchedule does, in the timezone tz, def when tz is empty, or
// UTC when both are, loading named zones through load, and returns its schedule in that zone. Every failure matches
// [ErrInvalidSchedule]: parseSchedule's, a refused or unknown timezone, and an expression whose next tick after now is
// the zero time, which robfig returns when nothing matches within five years.
func checkSchedule(expr, tz, def string, now time.Time, load zoneLoader) (timing, error) {
	spec, err := parseSchedule(expr)
	if err != nil {
		return timing{}, err
	}

	t, err := resolveZone(cmp.Or(tz, def), load)
	if err != nil {
		return timing{}, err
	}

	// The Location field wins over time.Local, which the parser stored and which an app may reassign later.
	spec.Location = t.loc
	t.spec = spec

	if spec.Next(now.In(t.loc)).IsZero() {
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

// next returns the schedule's first tick after now, in its zone.
func (t timing) next(now time.Time) time.Time {
	return t.spec.Next(now.In(t.loc))
}
