package schedule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/alitto/pond/v2"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/lock"
)

// stopReserve is how much of its context's time to its deadline [Scheduler.Stop] leaves for the app's later stop
// steps, as queue's worker leaves its own.
const stopReserve = time.Second

// Params is [New]'s input.
type Params struct {
	fx.In

	// Locker claims each tick and keeps a job from overlapping its own runs. [Module] takes it from lock's Module.
	Locker *lock.Locker

	// Jobs are the jobs and sources to run, from [JobGroup] under fx.
	Jobs []Job `group:"schedule:job"`

	// Logger logs failed, panicked and skipped runs, failed source reads and skipped entries. Absent, nothing is
	// logged.
	Logger *slog.Logger `optional:"true"`

	// TracerProvider and MeterProvider record a span per run, and count runs by job and outcome, run durations,
	// failed source reads and skipped entries, when either is set. Each one absent is a no-op, never OpenTelemetry's
	// global.
	TracerProvider trace.TracerProvider `optional:"true"`
	MeterProvider  metric.MeterProvider `optional:"true"`
}

// Scheduler runs jobs, and sources' entries, at their ticks, each tick on at most one of the replicas sharing its lock
// store. Building it starts nothing: [Scheduler.Serve] runs it, as the runner [ProvideRunner] registers does, and
// [Scheduler.Stop] waits for its runs and source reads. It's safe for concurrent use.
type Scheduler struct {
	locker   *lock.Locker
	logger   *slog.Logger
	instr    *instruments
	interval time.Duration

	// concurrency caps the runs each Serve has in progress at once.
	concurrency int
	tasks       []*task

	// now reads the present and beforeFire, when set, runs after the loop's timer fires and before it handles the
	// fired items. Both are seams for tests, which give a replica a clock running behind or hold it as if suspended.
	now        func() time.Time
	beforeFire func()

	// pending tracks the runs and source reads still going, which Stop waits for, a run counting from when its tick is
	// handed to the pool, waiting for a slot included; running and reading count each, so Stop can tell none from some
	// without waiting and say what it abandons.
	pending sync.WaitGroup
	running atomic.Int64
	reading atomic.Int64

	// requests holds each source reader's one-slot refresh channel while Serve runs, and nothing otherwise.
	mu       sync.Mutex
	requests []chan struct{}
}

// task is a checked [Job]: its name, what it runs, and its schedule, or a source's zone. sourced tells a source from a
// job.
type task struct {
	name    string
	fn      func(ctx context.Context) error
	source  Source
	sourced bool
	timing  timing
	overlap bool
}

// New returns a [Scheduler] for p.Jobs, built with cfg, which it trusts, as it was validated where it was loaded, and
// s. It checks s, failing for a negative [Settings.RefreshInterval]
// under its field path, and each job: [ErrInvalidName] for its name, [ErrInvalidSchedule] for a job's cron expression
// or timezone, or a source's timezone, [ErrNothingToRun] for a job with no function or a source with no [Source], a
// nil pointer, func, map, slice or channel inside it included, each naming it, and [ErrDuplicateJob] for a name given
// twice. Every problem is reported, joined.
func New(cfg Config, s Settings, p Params) (*Scheduler, error) {
	var errs []error

	if err := s.check(); err != nil {
		errs = append(errs, fmt.Errorf("validating settings: %w", err))
	}

	now := time.Now()
	tasks := make([]*task, 0, len(p.Jobs))
	names := make([]string, 0, len(p.Jobs))

	for _, j := range p.Jobs {
		names = append(names, j.name)

		t, err := j.check(now)
		runErr := j.checkRunnable()

		if err != nil || runErr != nil {
			errs = append(errs, err, runErr)

			continue
		}

		tasks = append(tasks, &task{
			name:    j.name,
			fn:      j.fn,
			source:  j.source,
			sourced: j.sourced,
			timing:  t,
			overlap: j.overlap,
		})
	}

	errs = append(errs, duplicates(names))

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	instr, err := newInstruments(p.TracerProvider, p.MeterProvider)
	if err != nil {
		return nil, err
	}

	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &Scheduler{
		locker:      p.Locker,
		logger:      logger,
		instr:       instr,
		interval:    s.refreshInterval(),
		concurrency: cfg.concurrency(),
		tasks:       tasks,
		now:         time.Now,
	}, nil
}

// Serve runs the scheduler until ctx ends: a reader per source, and the loop that hands each job's and entry's ticks
// to a pool of [Config.Concurrency] workers, which runs them on contexts derived from ctx; a tick beyond the cap waits
// for a slot. It then hands over no further tick, and returns nil once the loop has, leaving the runs in flight or
// waiting, and any source read still inside [Source.Entries], to [Scheduler.Stop]; a read finishing after that isn't
// applied, and a tick that gets its slot after ctx ended is stopped without claiming. Run it once at a time per
// Scheduler: claims still keep each tick to one run, but a second Serve at the same time would duplicate the loop and
// every read. The Locker's store must be open, as starting the app's lifecycle opens it; the runner [ProvideRunner]
// registers calls Serve.
func (s *Scheduler) Serve(ctx context.Context) error {
	reads := make(chan read)

	var requests []chan struct{}

	for _, t := range s.tasks {
		if t.sourced {
			rd := newReader(s, t)
			requests = append(requests, rd.requests)

			s.reading.Add(1)

			s.pending.Go(func() {
				defer s.reading.Add(-1)

				rd.serve(ctx, reads)
			})
		}
	}

	// The pool's queue is unbounded, so the loop never blocks handing over a tick. It isn't stopped: its workers exit
	// once the queue is empty, and nothing hands it a tick once the loop has returned. Its own panic recovery would drop
	// a panic silently, so the run recovers its own.
	pool := pond.NewPool(s.concurrency, pond.WithoutPanicRecovery())

	s.setRequests(requests)
	s.loop(ctx, reads, pool)
	s.setRequests(nil)

	return nil
}

// Stop waits for the runs and source reads [Scheduler.Serve] started until a second (stopReserve) before ctx's
// deadline, or until ctx ends when it has none, so the app's later stop steps, such as closing the Locker's store and
// flushing telemetry, keep that second whatever a job or source does. Runs and reads still going then are abandoned
// and logged at warn, with how many of each: a run's claim was never going to be released, and its run lock expires
// within a minute. Call it once Serve has returned, so no run starts while it waits, and before the Locker's store
// closes. It returns nil, at once when nothing is in flight, even with ctx already ended. The runner [ProvideRunner]
// registers calls it when the app stops.
func (s *Scheduler) Stop(ctx context.Context) error {
	if s.running.Load() == 0 && s.reading.Load() == 0 {
		return nil
	}

	done := make(chan struct{})

	go func() {
		s.pending.Wait()
		close(done)
	}()

	var reserve <-chan time.Time

	if deadline, ok := ctx.Deadline(); ok {
		t := time.NewTimer(time.Until(deadline.Add(-stopReserve)))
		defer t.Stop()

		reserve = t.C
	}

	select {
	case <-done:
		return nil
	case <-reserve:
	case <-ctx.Done():
	}

	// The last run or read may have finished meanwhile; only those still going are abandoned.
	if runs, reads := s.running.Load(), s.reading.Load(); runs > 0 || reads > 0 {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "abandoning schedule runs and reads still in flight",
			slog.Int64("runs", runs), slog.Int64("reads", reads))
	}

	return nil
}

// Refresh asks every source to be read again now, without waiting for the refresh interval, such as after the app
// changes an entry. It never blocks: requests made while a source is being read lead to one more read of it once that
// read ends. While [Scheduler.Serve] isn't running, it does nothing.
func (s *Scheduler) Refresh() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, c := range s.requests {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

// setRequests makes [Scheduler.Refresh] signal requests, each a reader's one-slot channel.
func (s *Scheduler) setRequests(requests []chan struct{}) {
	s.mu.Lock()
	s.requests = requests
	s.mu.Unlock()
}

// duplicates returns an error matching [ErrDuplicateJob] for each name given more than once, in sorted order, joined.
func duplicates(names []string) error {
	names = slices.Sorted(slices.Values(names))

	var errs []error

	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] && (i == 1 || names[i] != names[i-2]) {
			errs = append(errs, fmt.Errorf("%w: %q", ErrDuplicateJob, names[i]))
		}
	}

	return errors.Join(errs...)
}
