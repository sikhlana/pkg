package lock

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// Run takes the lock if it's free and calls fn under it, releasing the lock when fn returns, panics or exits its
// goroutine through [runtime.Goexit], and re-raising the panic after the release. When another owner holds the lock,
// fn isn't called and Run returns false with a nil error. Otherwise it returns true and fn's error. The handle stays
// claimed until the release, so every acquire on it meanwhile fails with [ErrAlreadyHeld].
//
// While fn runs, the lease is refreshed a third of its TTL after the last acquire or refresh was sent, and a refresh
// that fails, or gets no answer within a sixth of the TTL, is sent again while there's time. When a refresh reports the
// lease lost, or no refresh succeeds before a third of the TTL is left of the lease's last confirmed expiry, fn's
// context is cancelled with cause [ErrLeaseLost] and Run's error matches [ErrLeaseLost]: fn decides how to stop, since
// nothing can stop it. The release runs even when ctx has ended, bounded by the TTL or 5s, whichever is shorter; a
// failed release is logged and joined to the error, and the lease then ends at its TTL.
//
// A store failure while acquiring is returned without calling fn, after one owner-checked release, since the store may
// have taken the name; a ctx that ended before the acquire reaches no store and needs none. Run fails with
// [ErrAlreadyHeld] when the handle holds the lock, and with [ErrInvalidLockName], [ErrInvalidTTL] or [ErrNotStarted]
// without calling the store.
func (k *Lock) Run(ctx context.Context, fn func(ctx context.Context) error) (bool, error) {
	s, err := k.begin()
	if err != nil {
		return false, err
	}

	defer k.end()

	sent, err := k.acquire(ctx, s, 0, false)

	if errors.Is(err, ErrNotAcquired) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	return true, k.run(ctx, s, sent, fn)
}

// AcquireRun waits up to wait for the lock, as [Lock.Acquire] does, then calls fn under it, as [Lock.Run] does. It
// returns [ErrNotAcquired] when the wait passes first, and ctx's error when ctx ends first, without calling fn; a wait
// of zero or less makes one attempt bounded only by ctx. fn's error comes back unchanged, so [ErrNotAcquired] alone
// doesn't prove fn didn't run: an fn taking an inner lock can return it too.
func (k *Lock) AcquireRun(ctx context.Context, wait time.Duration, fn func(ctx context.Context) error) error {
	s, err := k.begin()
	if err != nil {
		return err
	}

	defer k.end()

	sent, err := k.acquire(ctx, s, wait, true)
	if err != nil {
		return err
	}

	return k.run(ctx, s, sent, fn)
}

// run calls fn under the lease confirmed by the acquire sent at sent, keeping it alive meanwhile, then stops the
// keep-alive and releases the lease, from a defer, so a panic or a Goexit in fn doesn't skip them.
func (k *Lock) run(ctx context.Context, s Store, sent time.Time, fn func(ctx context.Context) error) error {
	runCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	ka := k.keepAlive(ctx, s, sent, cancel)

	var (
		fnErr, relErr error
		lost          bool
	)

	func() {
		defer func() {
			lost = ka.stop()
			relErr = k.finish(ctx, s)
		}()

		fnErr = fn(runCtx)
	}()

	err := fnErr

	if lost && !errors.Is(err, ErrLeaseLost) {
		err = errors.Join(err, ErrLeaseLost)
	}

	if relErr != nil {
		err = errors.Join(err, relErr)
	}

	return err
}

// finish releases the lease after a run, or after an acquire whose store call failed, outliving ctx but bounded by the
// TTL or releaseTimeout, whichever is shorter, so a caller never waits long on a store it can't reach. A failed release
// is logged.
func (k *Lock) finish(ctx context.Context, s Store) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), min(k.ttl, releaseTimeout))
	defer cancel()

	_, err := k.release(ctx, s)
	if err != nil {
		k.warnRelease(ctx, err)
	}

	return err
}

// warnRelease logs a release that failed with err.
func (k *Lock) warnRelease(ctx context.Context, err error) {
	k.locker.logger.LogAttrs(ctx, slog.LevelWarn, "releasing lock",
		slog.String("lock", k.name), slog.String("error", err.Error()))
}

// releaseTimeout bounds a release the core makes on its own, after a run or an acquire whose outcome is unknown: the
// lease frees itself at its TTL anyway, so a caller whose store is unreachable shouldn't wait out a long one.
const releaseTimeout = 5 * time.Second

// refreshFraction divides the keep-alive interval into how long a refresh may take. Half leaves one that got no answer,
// such as on a connection that died without closing, as long again for a second.
const refreshFraction = 2

// retryFraction divides the keep-alive interval into how long after a failed refresh was sent it's retried.
const retryFraction = 4

// keepAlive refreshes a run's lease a third of its TTL after each acquire or refresh was sent, and cancels the run
// with [ErrLeaseLost] once a refresh reports the lease lost or its deadline passes: a third of the TTL before the
// lease's last confirmed expiry. The deadline fires from its own timer, so a refresh blocked in the store can't delay
// it, and no refresh's context outlasts it.
type keepAlive struct {
	k        *Lock
	s        Store
	interval time.Duration
	cancel   context.CancelCauseFunc

	// loopCtx ends the refresh loop, and done is closed once the loop has returned.
	loopCtx  context.Context
	stopLoop context.CancelFunc
	done     chan struct{}

	// losing counts a lose in progress past setting lost, which stop waits for, so nothing is cancelled, counted or
	// logged after the run returns.
	losing sync.WaitGroup

	mu       sync.Mutex
	deadline time.Time
	timer    *time.Timer
	lost     bool
	stopped  bool
}

// keepAlive starts keeping alive the lease confirmed by the acquire sent at sent, cancelling the run through cancel
// once it's lost.
func (k *Lock) keepAlive(ctx context.Context, s Store, sent time.Time, cancel context.CancelCauseFunc) *keepAlive {
	interval := k.ttl / 3
	loopCtx, stopLoop := context.WithCancel(context.WithoutCancel(ctx))

	ka := &keepAlive{
		k:        k,
		s:        s,
		interval: interval,
		cancel:   cancel,
		loopCtx:  loopCtx,
		stopLoop: stopLoop,
		done:     make(chan struct{}),
		deadline: sent.Add(k.ttl - interval),
	}

	ka.mu.Lock()
	ka.timer = time.AfterFunc(time.Until(ka.deadline), ka.expire)
	ka.mu.Unlock()

	go ka.loop(sent)

	return ka
}

// stop stops the keep-alive and waits for a refresh in flight and a lost lease being reported, reporting whether the
// lease was lost.
func (ka *keepAlive) stop() bool {
	ka.mu.Lock()
	ka.stopped = true
	ka.timer.Stop()
	ka.mu.Unlock()

	ka.stopLoop()
	<-ka.done
	ka.losing.Wait()

	ka.mu.Lock()
	defer ka.mu.Unlock()

	return ka.lost
}

// loop refreshes the lease a third of its TTL after the last acquire or refresh, sent at sent, was sent, until it's
// lost or stop is called. Scheduling from the send, not the reply, keeps a slow reply from eating into the window
// before the deadline. A refresh that gets no answer is given up on halfway through that window, and its late arrival
// does no harm, since a store refreshes only for the owner. A failed refresh is retried a quarter of the interval after
// it was sent, or at once when it took longer, so one transient error or dead connection doesn't lose a lease the store
// still holds; when that retry couldn't start before the deadline, the loop returns and leaves the lease to the
// deadline's timer.
func (ka *keepAlive) loop(sent time.Time) {
	defer close(ka.done)

	t := time.NewTimer(time.Until(sent.Add(ka.interval)))
	defer t.Stop()

	for {
		select {
		case <-ka.loopCtx.Done():
			return
		case <-t.C:
		}

		ka.mu.Lock()
		deadline, over := ka.deadline, ka.lost || ka.stopped
		ka.mu.Unlock()

		if over {
			return
		}

		ctx, cancel := context.WithTimeout(ka.loopCtx, min(ka.interval/refreshFraction, time.Until(deadline)))
		ok, refreshSent, err := ka.k.refresh(ctx, ka.s)

		cancel()

		switch {
		case err != nil:
			// A retry that can't start before the deadline is pointless: the deadline's timer loses the lease.
			retry := max(time.Until(refreshSent.Add(ka.interval/retryFraction)), 0)

			if retry >= time.Until(deadline) {
				return
			}

			t.Reset(retry)
		case ok:
			ka.extend(refreshSent)
			t.Reset(time.Until(refreshSent.Add(ka.interval)))
		default:
			ka.lose("refresh reported the lease lost", false)

			return
		}
	}
}

// extend moves the deadline to a third of the TTL before the expiry of the refresh sent at sent.
func (ka *keepAlive) extend(sent time.Time) {
	ka.mu.Lock()
	defer ka.mu.Unlock()

	if ka.lost || ka.stopped {
		return
	}

	ka.deadline = sent.Add(ka.k.ttl - ka.interval)
	ka.timer.Reset(time.Until(ka.deadline))
}

// expire loses the lease once its deadline has passed. A refresh that moved the deadline since the timer fired wins.
func (ka *keepAlive) expire() {
	ka.lose("no refresh succeeded before the deadline", true)
}

// lose cancels the run with [ErrLeaseLost], counts the lost lease and logs it, once, unless the keep-alive has stopped
// or, with expired set, the deadline hasn't passed.
func (ka *keepAlive) lose(reason string, expired bool) {
	ka.mu.Lock()

	if ka.lost || ka.stopped || expired && time.Now().Before(ka.deadline) {
		ka.mu.Unlock()

		return
	}

	ka.lost = true
	ka.losing.Add(1)
	ka.mu.Unlock()

	defer ka.losing.Done()

	ka.cancel(ErrLeaseLost)
	ka.k.locker.instr.loseLease(ka.loopCtx)
	ka.k.locker.logger.LogAttrs(ka.loopCtx, slog.LevelWarn, "lock lease lost",
		slog.String("lock", ka.k.name), slog.String("reason", reason))
}
