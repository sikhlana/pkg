package schedule

import (
	"context"
	"fmt"
	"reflect"
	"time"

	"go.uber.org/fx"
)

// maxNameLength is the longest job or source name, in bytes: with a 100-byte key, it keeps a claim's lock name within
// lock's 200 bytes.
const maxNameLength = 64

// JobGroup is the fx group tag the [Scheduler] takes its jobs from. [ProvideJob] and [ProvideSource] register into it;
// a [Job] annotated into it directly, such as one [NewJob] builds, joins them, and a name it shares with one of theirs
// fails when the Scheduler is built.
const JobGroup = `group:"schedule:job"`

// builtJob and builtSource name a [ProvideJob] or [ProvideSource] constructor's result inside the private module that
// pairs it with its name, and registeredName is the group of names they register, which [Module] checks for
// duplicates without building any constructor.
const (
	builtJob       = `name:"schedule:job::built"`
	builtSource    = `name:"schedule:source::built"`
	registeredName = `group:"schedule:job::registered"`
)

// Job is a named job for the [Scheduler]: a function run on a cron schedule ([NewJob]), or a [Source] whose entries
// each run on their own ([NewSourceJob]). Jobs and sources share one namespace.
type Job struct {
	name     string
	cron     string
	fn       func(ctx context.Context) error
	source   Source
	timezone string
	overlap  bool

	// sourced is set for a source, whose Source [ProvideSource] supplies only once fx builds it.
	sourced bool
}

// JobOption sets an optional behaviour of a job or source.
type JobOption func(*Job)

// registered is a name [ProvideJob] or [ProvideSource] registered.
type registered string

// jobParams is the input of the adapter [ProvideJob] registers to pair a built function with its name.
type jobParams struct {
	fx.In

	Fn func(ctx context.Context) error `name:"schedule:job::built"`
}

// sourceParams is the input of the adapter [ProvideSource] registers to pair a built source with its name.
type sourceParams struct {
	fx.In

	Source Source `name:"schedule:source::built"`
}

// AllowOverlap lets a tick run while the job, or the source's entry, still runs from an earlier tick, on this replica
// or another. Without it, such a tick is skipped and counted as overlapped.
func AllowOverlap() JobOption {
	return func(j *Job) {
		j.overlap = true
	}
}

// WithTimezone sets the IANA timezone a job runs in, or the one a source's entries run in when they name none, such
// as Europe/London. Without it, they run in UTC. Local is refused, so the host's zone never applies.
func WithTimezone(tz string) JobOption {
	return func(j *Job) {
		j.timezone = tz
	}
}

// NewJob returns the job name, running fn at each tick of the cron expression cron: the five standard fields, or a
// descriptor such as @hourly. Its name, expression and timezone are checked when the [Scheduler] is built. A nil
// option is skipped.
func NewJob(name, cron string, fn func(ctx context.Context) error, opts ...JobOption) Job {
	return apply(Job{name: name, cron: cron, fn: fn}, opts)
}

// NewSourceJob returns the source name, whose entries src lists and runs by key. Its name and timezone are checked
// when the [Scheduler] is built, and its entries at each read. A nil option is skipped.
func NewSourceJob(name string, src Source, opts ...JobOption) Job {
	return apply(Job{name: name, source: src, sourced: true}, opts)
}

// ProvideJob registers the job name, running at each tick of the cron expression cron the function constructor
// builds from the graph. constructor can take any parameters fx can supply, and returns a
// func(ctx context.Context) error, optionally followed by an error; it's built only when the [Scheduler] is, so a
// command that never injects it builds none. The name and the expression's syntax are checked when ProvideJob is
// called: an invalid name fails startup with [ErrInvalidName], and a malformed expression, @every or a TZ= or CRON_TZ=
// prefix with [ErrInvalidSchedule], naming the job. The timezone, and whether the expression ever fires, are checked
// when the [Scheduler] is built, also failing with ErrInvalidSchedule, so no zone is loaded in package init, before
// time/tzdata registers its zone data. A name registered twice fails startup with [ErrDuplicateJob].
func ProvideJob(name, cron string, constructor any, opts ...JobOption) fx.Option {
	j := NewJob(name, cron, nil, opts...)

	if err := j.checkDeclared(); err != nil {
		return fx.Error(err)
	}

	return wiring.Module(
		fx.Provide(fx.Private, fx.Annotate(constructor, fx.ResultTags(builtJob))),
		fx.Provide(fx.Annotate(func(p jobParams) Job {
			built := j
			built.fn = p.Fn

			return built
		}, fx.ResultTags(JobGroup))),
		fx.Supply(fx.Annotate(registered(name), fx.ResultTags(registeredName))),
	)
}

// ProvideSource registers the source name, whose entries the [Source] constructor builds from the graph lists and
// runs by key. constructor can take any parameters fx can supply, and returns any type that implements [Source],
// optionally followed by an error; it's built only when the [Scheduler] is, so a command that never injects it builds
// none. A nil Source, a nil pointer included, fails startup with [ErrNothingToRun]. The name is checked when
// ProvideSource is called, an invalid one failing startup with [ErrInvalidName]; the timezone is checked when the
// Scheduler is built, a refused one failing with [ErrInvalidSchedule], naming the source, so no zone is loaded in
// package init. A name registered twice fails startup with [ErrDuplicateJob].
func ProvideSource(name string, constructor any, opts ...JobOption) fx.Option {
	j := NewSourceJob(name, nil, opts...)

	if err := j.checkDeclared(); err != nil {
		return fx.Error(err)
	}

	return wiring.Module(
		fx.Provide(fx.Private, fx.Annotate(constructor, fx.As(new(Source)), fx.ResultTags(builtSource))),
		fx.Provide(fx.Annotate(func(p sourceParams) Job {
			built := j
			built.source = p.Source

			return built
		}, fx.ResultTags(JobGroup))),
		fx.Supply(fx.Annotate(registered(name), fx.ResultTags(registeredName))),
	)
}

// checkDeclared returns an error naming j for what can be checked without loading a timezone: [ErrInvalidName] for its
// name, and [ErrInvalidSchedule] for a job's cron expression as parseSchedule checks it. [ProvideJob] and
// [ProvideSource] call it, often in package init, before time/tzdata registers its zone data, so a zone is loaded
// only once the [Scheduler] is built.
func (j Job) checkDeclared() error {
	if err := checkName(j.name); err != nil {
		return err
	}

	if j.sourced {
		return nil
	}

	if _, err := parseSchedule(j.cron); err != nil {
		return fmt.Errorf("checking job %s: %w", j.name, err)
	}

	return nil
}

// check returns j's schedule, or a source's zone, or an error naming j: [ErrInvalidName] for its name, and
// [ErrInvalidSchedule] for its cron expression or timezone.
func (j Job) check(now time.Time) (timing, error) {
	if err := checkName(j.name); err != nil {
		return timing{}, err
	}

	if j.sourced {
		t, err := resolveZone(j.timezone, time.LoadLocation)
		if err != nil {
			return timing{}, fmt.Errorf("checking source %s: %w", j.name, err)
		}

		return t, nil
	}

	t, err := checkSchedule(j.cron, j.timezone, "", now, time.LoadLocation)
	if err != nil {
		return timing{}, fmt.Errorf("checking job %s: %w", j.name, err)
	}

	return t, nil
}

// checkRunnable returns an error matching [ErrNothingToRun], naming j, for a job with no function or a source with no
// [Source], which would otherwise panic at each tick or each read. A Source that's a nil pointer, func, map, slice or
// channel counts as none, since a constructor returning one, such as nil, nil when a feature is off, almost always
// means none.
func (j Job) checkRunnable() error {
	switch {
	case j.sourced && isNil(j.source):
		return fmt.Errorf("checking source %s: %w", j.name, ErrNothingToRun)
	case !j.sourced && j.fn == nil:
		return fmt.Errorf("checking job %s: %w", j.name, ErrNothingToRun)
	default:
		return nil
	}
}

// isNil reports whether v is nil, or a nil pointer, func, map, slice or channel behind an interface.
func isNil(v any) bool {
	if v == nil {
		return true
	}

	rv := reflect.ValueOf(v)

	switch rv.Kind() { //nolint:exhaustive // Only kinds that can be nil are checked; the rest never are.
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return rv.IsNil()
	default:
		return false
	}
}

// apply returns j with opts applied, skipping nil ones.
func apply(j Job, opts []JobOption) Job {
	for _, opt := range opts {
		if opt != nil {
			opt(&j)
		}
	}

	return j
}

// checkName returns an error matching [ErrInvalidName] unless name passes fxwiring's name rule and is at most
// maxNameLength bytes.
func checkName(name string) error {
	if err := wiring.CheckName(name); err != nil {
		return err
	}

	if len(name) > maxNameLength {
		return fmt.Errorf("%w: schedule: %q is longer than %d bytes", ErrInvalidName, name, maxNameLength)
	}

	return nil
}
