package schedule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"go.saifmahmud.name/pkg/lock"
)

// runLockTTL is the lease on a job's run lock, kept alive while the job runs: it bounds only how long a replica that
// dies mid-run blocks the job.
const runLockTTL = time.Minute

// claimMargin is how long a tick's claim outlives the item's following tick, so a replica whose clock runs up to that
// much behind still finds it.
const claimMargin = 5 * time.Minute

// fallWindow is how far either side of a tick its claim looks for a fall in its zone's UTC offset, which brings a
// clock time round again: after it, to keep the claim until the repeat, and before it, to name the repeat by the first
// occurrence. It's the largest fall in current zone data, Antarctica/Troll's two hours from +02 to +00.
const fallWindow = 2 * time.Hour

// claimFormat is the UTC instant a claim's name carries: a fixed width, so no key makes two claims' names equal.
const claimFormat = "20060102T1504Z"

// tickContextKey is the context key [TickFrom] reads.
type tickContextKey struct{}

// run is one tick of a job or entry on this replica.
type run struct {
	task *task

	// key is an entry's key, empty for a job.
	key string

	// tick is the scheduled time the run is for, in the item's zone, and following the item's tick after it.
	tick      time.Time
	following time.Time
}

// result is how a tick ended on this replica: its outcome, the error behind it when there is one, a panic's stack,
// and, when the function started, how long it ran.
type result struct {
	outcome outcome
	err     error
	stack   []byte
	started bool
	took    time.Duration
}

// TickFrom returns the tick the run under ctx is for, in its job's or entry's timezone: the scheduled time, not when
// the run started, so a job can build idempotent work from it, such as a queue message ID of the job, key and tick. It
// returns false for a context no run gave.
func TickFrom(ctx context.Context) (time.Time, bool) {
	tick, ok := ctx.Value(tickContextKey{}).(time.Time)

	return tick, ok
}

// run runs r inside its span, with the tick on its context, then logs how it ended.
func (s *Scheduler) run(ctx context.Context, r run) {
	ctx = context.WithValue(ctx, tickContextKey{}, r.tick)

	s.instr.run(ctx, r.task.name, r.key, r.tick, func(ctx context.Context) result {
		res := s.guard(ctx, r)

		s.log(ctx, r, res)

		return res
	})
}

// guard runs attempt, recovering a panic outside the job's own function, such as in a lock store, into a panicked
// result with its stack, so it's logged and counted like a job's.
func (s *Scheduler) guard(ctx context.Context, r run) result {
	var res result

	func() {
		defer func() {
			if v := recover(); v != nil {
				res = result{outcome: outcomePanicked, err: fmt.Errorf("%w: %v", ErrPanicked, v), stack: debug.Stack()}
			}
		}()

		res = s.attempt(ctx, r)
	}()

	return res
}

// recoverRun, deferred around a run, recovers a panic run's own recovery couldn't, such as in a log handler or an
// instrument, and logs it at error with its stack, so a scheduler is never left silently doing nothing.
func (s *Scheduler) recoverRun(ctx context.Context, r run) {
	if v := recover(); v != nil {
		s.logger.LogAttrs(ctx, slog.LevelError, "schedule run panicked",
			slog.String("job", r.task.name), slog.String("key", r.key), slog.Time("tick", r.tick),
			slog.Any("error", fmt.Errorf("%w: %v", ErrPanicked, v)), slog.String("stack", string(debug.Stack())))
	}
}

// attempt claims r's tick and, when it has the claim, calls r's function, under the job's run lock unless it allows
// overlap. The claim is a fresh handle on a name for the tick, never released, so a replica whose clock or timer runs
// late finds it taken after the winner has finished. A lock store failure, claiming or taking the run lock, skips the
// tick, since running unclaimed could run it twice. A tick cut off by ctx, the run's own context, ending is stopped
// rather than failed.
func (s *Scheduler) attempt(ctx context.Context, r run) result {
	switch {
	case ctx.Err() != nil:
		// It waited for a slot past the stop: nothing is claimed.
		return result{outcome: outcomeStopped}
	case !s.now().Before(r.following):
		// It waited for a slot, or its goroutine was starved, until its following tick: a claim now could land after
		// another replica's had expired, so none is made.
		return result{outcome: outcomeLate, err: fmt.Errorf("%w: started after the following tick %s", ErrLate,
			r.following.Format(time.RFC3339))}
	}

	claimed, err := s.claim(ctx, r)
	if err != nil {
		// A claim the following tick cut off, as one that got its slot just before it does, is late, not a store fault.
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) && !s.now().Before(r.following) {
			return result{outcome: outcomeLate, err: fmt.Errorf("%w: claim not taken by the following tick %s: %w",
				ErrLate, r.following.Format(time.RFC3339), err)}
		}

		return acquireFailed(ctx, fmt.Errorf("claiming tick: %w", err))
	}

	// Already held: another replica ran the tick, or its clock time already ran in an hour daylight saving repeats.
	if !claimed {
		return result{outcome: outcomeClaimedElsewhere}
	}

	if r.task.overlap {
		return stopped(ctx, r.call(ctx))
	}

	var (
		res  result
		late bool
	)

	ran, err := s.locker.Lock(r.lockName(), runLockTTL).Run(ctx, func(ctx context.Context) error {
		// A run lock taken only after the following tick, past a store that stalled once the claim landed, would run a
		// stale tick and skip the current one as overlapped. A deadline on Run's context would cut the job off too.
		if !s.now().Before(r.following) {
			late = true

			return nil
		}

		res = r.call(ctx)

		return res.err
	})

	switch {
	case !ran && err != nil:
		return acquireFailed(ctx, fmt.Errorf("taking run lock: %w", err))
	case !ran:
		return result{outcome: outcomeOverlapped}
	case late:
		return lateRunLock(ctx, r)
	case errors.Is(err, lock.ErrLeaseLost):
		// The run's lease was lost, whatever the function returned.
		res.err = err

		if res.outcome == outcomeSucceeded {
			res.outcome = outcomeFailed
		}
	}

	// A failed release of the run lock alone leaves the function's outcome: lock logs it, and the work is done.
	return stopped(ctx, res)
}

// claim takes a fresh handle on r's claim, bounded by the item's following tick on s's clock: a claim that hasn't
// landed by then, stuck in a partition with a store bounded only by its context's deadline, could land after every
// other replica's claim had expired and run the tick again, so it fails, and lock releases it in case it landed. Until
// the following tick, every replica's claim on the tick is still held, even with a clock up to claimMargin behind.
func (s *Scheduler) claim(ctx context.Context, r run) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, r.following.Sub(s.now()))
	defer cancel()

	return s.locker.Lock(r.claimName(), r.claimTTL()).TryAcquire(ctx)
}

// lateRunLock returns the result of a tick whose run lock was taken only after its following tick, so its function
// didn't run: late, or stopped when ctx, the run's own context, had ended.
func lateRunLock(ctx context.Context, r run) result {
	err := fmt.Errorf("%w: run lock taken after the following tick %s", ErrLate, r.following.Format(time.RFC3339))

	if ctx.Err() != nil {
		return result{outcome: outcomeStopped, err: err}
	}

	return result{outcome: outcomeLate, err: err}
}

// acquireFailed returns the result of a tick whose claim or run lock failed with err: stopped when it failed only
// because ctx ended, and lock_failed otherwise.
func acquireFailed(ctx context.Context, err error) result {
	if cutOff(ctx, err) {
		return result{outcome: outcomeStopped, err: err}
	}

	return result{outcome: outcomeLockFailed, err: err}
}

// stopped returns res as stopped when its function failed only because ctx, the run's own context, ended. A function
// that returned nil after ctx ended stays succeeded, and one that panicked stays panicked.
func stopped(ctx context.Context, res result) result {
	if res.outcome == outcomeFailed && cutOff(ctx, res.err) {
		res.outcome = outcomeStopped
	}

	return res
}

// cutOff reports whether err is ctx ending: ctx has ended, and err is a context error and not a lost lease, which
// cancels a run's context too but is a failure.
func cutOff(ctx context.Context, err error) bool {
	return ctx.Err() != nil && !errors.Is(err, lock.ErrLeaseLost) &&
		(errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded))
}

// call calls r's function, the job's or its source's Run with its key, in a goroutine of its own, so a function that
// exits through [runtime.Goexit], as t.FailNow does, ends only that goroutine, which can't be stopped once it starts
// unwinding, and fails with [ErrExited], as kernelrun treats a runner that exits so. A panic is recovered into an error
// wrapping [ErrPanicked], with its stack.
func (r run) call(ctx context.Context) result {
	start := time.Now()
	done := make(chan result, 1)

	go func() {
		returned := false

		defer func() {
			if v := recover(); v != nil {
				done <- result{outcome: outcomePanicked, err: fmt.Errorf("%w: %v", ErrPanicked, v), stack: debug.Stack()}

				return
			}

			if !returned {
				done <- result{outcome: outcomeFailed, err: ErrExited}
			}
		}()

		var err error

		if r.task.sourced {
			err = r.task.source.Run(ctx, r.key)
		} else {
			err = r.task.fn(ctx)
		}

		returned = true

		if err != nil {
			done <- result{outcome: outcomeFailed, err: err}

			return
		}

		done <- result{outcome: outcomeSucceeded}
	}()

	res := <-done
	res.started = true
	res.took = time.Since(start)

	return res
}

// claimName returns the name r's tick is claimed under: schedule:tick:<name>[:<key>]:<instant>, the instant being the
// first occurrence of the tick's clock time, in UTC. A clock time daylight saving repeats so finds its first
// occurrence's claim, two zones that put a tick on the same instant, as a timezone change between replicas' reads can
// (UTC and Europe/London in winter), share one claim, and zones that put it on different instants keep apart.
func (r run) claimName() string {
	stamp := firstOccurrence(r.tick).UTC().Format(claimFormat)

	if r.key == "" {
		return "schedule:tick:" + r.task.name + ":" + stamp
	}

	return "schedule:tick:" + r.task.name + ":" + r.key + ":" + stamp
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

// claimTTL returns how long r's claim lasts: until the item's following tick plus claimMargin, plus, within
// fallWindow before daylight saving falls back, the size of the fall, so the claim is still held when the clock time
// comes round again.
func (r run) claimTTL() time.Duration {
	ttl := r.following.Sub(r.tick) + claimMargin

	_, at := r.tick.Zone()
	_, later := r.tick.Add(fallWindow).Zone()

	if fall := at - later; fall > 0 {
		ttl += time.Duration(fall) * time.Second
	}

	return ttl
}

// lockName returns the name of r's run lock, which a job holds while it runs unless it allows overlap:
// schedule:run:<name>[:<key>].
func (r run) lockName() string {
	if r.key == "" {
		return "schedule:run:" + r.task.name
	}

	return "schedule:run:" + r.task.name + ":" + r.key
}

// log logs how r ended: at error when it failed or panicked, or when the lock store failed; at warn when an earlier
// run still ran or the tick was late; and at info when the app stopping cut it off. An entry's skipped ticks, a lock
// store failure, an overlap or a late tick, are logged at debug instead, since the counter already carries them and a
// store outage or a slow source would otherwise log once per entry per tick.
func (s *Scheduler) log(ctx context.Context, r run, res result) {
	attrs := []slog.Attr{slog.String("job", r.task.name)}

	if r.key != "" {
		attrs = append(attrs, slog.String("key", r.key))
	}

	attrs = append(attrs, slog.Time("tick", r.tick))

	switch res.outcome {
	case outcomeFailed:
		s.logger.LogAttrs(ctx, slog.LevelError, "schedule run failed",
			append(attrs, slog.Any("error", res.err))...)
	case outcomePanicked:
		s.logger.LogAttrs(ctx, slog.LevelError, "schedule run panicked",
			append(attrs, slog.Any("error", res.err), slog.String("stack", string(res.stack)))...)
	case outcomeLockFailed:
		s.logger.LogAttrs(ctx, entryLevel(r, slog.LevelError), "schedule tick skipped: lock store failed",
			append(attrs, slog.Any("error", res.err))...)
	case outcomeOverlapped:
		s.logger.LogAttrs(ctx, entryLevel(r, slog.LevelWarn), "schedule tick skipped: still running", attrs...)
	case outcomeStopped:
		// A tick the stop cut off while it waited for a slot claimed nothing, so it isn't logged.
		if res.err == nil {
			return
		}

		s.logger.LogAttrs(ctx, slog.LevelInfo, "schedule run stopped", append(attrs, slog.Any("error", res.err))...)
	case outcomeLate:
		s.logger.LogAttrs(ctx, entryLevel(r, slog.LevelWarn), "schedule tick skipped: started after its following tick",
			append(attrs, slog.Any("error", res.err))...)
	case outcomeSucceeded, outcomeClaimedElsewhere:
	}
}

// entryLevel returns level for a job's tick, and debug for an entry's: a store outage or a batch the cap can't drain
// would otherwise log once per entry per tick, and schedule.runs already carries the signal.
func entryLevel(r run, level slog.Level) slog.Level {
	if r.key != "" {
		return slog.LevelDebug
	}

	return level
}
