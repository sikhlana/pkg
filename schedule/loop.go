package schedule

import (
	"context"
	"iter"
	"time"

	"github.com/alitto/pond/v2"
)

// maxWait is the longest the loop waits before re-reading the clock.
const maxWait = time.Minute

// item is one schedule the loop keeps: a job, or one entry of a source.
type item struct {
	task *task

	// key and entry are an entry's key and the entry as its source listed it, to tell when it changes; both are zero
	// for a job.
	key   string
	entry Entry

	timing timing

	// next is the item's next tick, in its zone, or zero when it has none within robfig's five-year search.
	next time.Time
}

// table is the loop's scheduled items: the jobs in code, and each source's entries by key.
type table struct {
	jobs    []*item
	entries map[string]map[string]*item
}

// loop waits on one timer set to the earliest next tick among its items, on reads and on ctx, until ctx ends. When the
// timer fires, it starts a run for every item whose tick has passed, and a read replaces its source's entries. Each
// item's first tick is the first after it's scheduled, so ticks before the loop starts, or before an entry is read,
// never run.
func (s *Scheduler) loop(ctx context.Context, reads <-chan read, pool pond.Pool) {
	tbl := s.newTable(s.now())

	timer := time.NewTimer(0)
	timer.Stop()

	defer timer.Stop()

	for {
		wake := s.arm(timer, tbl.earliest())

		select {
		case <-ctx.Done():
			return
		case r := <-reads:
			tbl.apply(r, s.now())
		case <-wake:
			if s.beforeFire != nil {
				s.beforeFire()
			}

			s.fire(ctx, pool, tbl.all(), s.now())
		}
	}
}

// newTable returns the table of the jobs in code, each scheduled from now.
func (s *Scheduler) newTable(now time.Time) *table {
	tbl := &table{entries: map[string]map[string]*item{}}

	for _, t := range s.tasks {
		if !t.sourced {
			tbl.jobs = append(tbl.jobs, &item{task: t, timing: t.timing, next: t.timing.next(now)})
		}
	}

	return tbl
}

// arm sets timer to fire at at, or within maxWait when at is further off, returning its channel, or stops it and
// returns nil when at is zero, so the loop waits on its other channels alone. A timer counts monotonic time, which
// stops while a host is suspended and ignores a wall-clock step, while ticks are wall-clock, so the loop re-reads the
// clock at least every maxWait, and a suspend or a step delays a tick by at most that.
func (s *Scheduler) arm(timer *time.Timer, at time.Time) <-chan time.Time {
	if at.IsZero() {
		timer.Stop()

		return nil
	}

	timer.Reset(min(at.Sub(s.now()), maxWait))

	return timer.C
}

// fire hands pool a run for every item whose next tick is at or before now, giving it the latest of its ticks at or
// before now, a scheduled time however late the timer fired, then moves the item's next tick to the first after that
// one, so ticks a pause skipped over aren't caught up. It hands over nothing once ctx has ended.
func (s *Scheduler) fire(ctx context.Context, pool pond.Pool, items iter.Seq[*item], now time.Time) {
	for it := range items {
		if ctx.Err() != nil {
			return
		}

		if it.next.IsZero() || it.next.After(now) {
			continue
		}

		tick := it.timing.latest(it.next, now)
		r := run{task: it.task, key: it.key, tick: tick, following: it.timing.spec.Next(tick)}

		s.running.Add(1)
		s.pending.Add(1)

		// A queued tick waits as this closure, not a parked goroutine. The pool is never stopped, so Go never fails.
		_ = pool.Go(func() {
			defer s.pending.Done()
			defer s.running.Add(-1)
			defer s.recoverRun(ctx, r)

			s.run(ctx, r)
		})

		it.next = r.following
	}
}

// apply replaces the source's entries with those of r: a new key, or one whose cron expression or timezone changed, is
// scheduled from now; an unchanged key keeps its next tick; and a key that's gone is dropped, while a run of it in
// flight finishes on its own context.
func (tbl *table) apply(r read, now time.Time) {
	old := tbl.entries[r.task.name]
	entries := make(map[string]*item, len(r.entries))

	for key, c := range r.entries {
		if it, ok := old[key]; ok && it.entry == c.entry {
			entries[key] = it

			continue
		}

		entries[key] = &item{task: r.task, key: key, entry: c.entry, timing: c.timing, next: c.timing.next(now)}
	}

	tbl.entries[r.task.name] = entries
}

// all returns every item in the table.
func (tbl *table) all() iter.Seq[*item] {
	return func(yield func(*item) bool) {
		for _, it := range tbl.jobs {
			if !yield(it) {
				return
			}
		}

		for _, entries := range tbl.entries {
			for _, it := range entries {
				if !yield(it) {
					return
				}
			}
		}
	}
}

// earliest returns the earliest next tick in the table, or zero when no item has one.
func (tbl *table) earliest() time.Time {
	var at time.Time

	for it := range tbl.all() {
		if !it.next.IsZero() && (at.IsZero() || it.next.Before(at)) {
			at = it.next
		}
	}

	return at
}

// latest returns the latest tick of t at or before now, stepping from from, a tick at or before now.
func (t timing) latest(from, now time.Time) time.Time {
	tick := from

	for next := t.spec.Next(tick); !next.IsZero() && !next.After(now); next = t.spec.Next(tick) {
		tick = next
	}

	return tick
}
