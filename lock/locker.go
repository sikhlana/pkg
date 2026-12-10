package lock

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	mathrand "math/rand/v2"
	"sync"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
)

// The bounds on a lock: names are what a store key and a span attribute can carry, and a TTL under a millisecond is
// one no store honours, and would leave the keep-alive interval at zero.
const (
	maxNameLength = 200
	minTTL        = time.Millisecond
)

// The backoff between polls while [Lock.Acquire] waits: from initialDelay, doubled to maxDelay, each varied by up to a
// fifth either way so waiters on one name don't poll together.
const (
	initialDelay = 50 * time.Millisecond
	maxDelay     = time.Second
	jitter       = 0.2
)

// Params is [New]'s input.
type Params struct {
	fx.In

	// Lifecycle opens the store when the app starts and closes it when the app stops.
	Lifecycle fx.Lifecycle

	// Store is the store [Config.Mode] selects. [Module] selects it from the registered stores.
	Store Store `name:"lock:store::selected"`

	// Logger logs a lease lost under a run and a run's failed release, at warn. Absent, nothing is logged.
	Logger *slog.Logger `optional:"true"`

	// TracerProvider and MeterProvider record a span per acquire, refresh and release, and count acquires by outcome,
	// leases lost and acquire durations, when either is set. Each one absent is a no-op, never OpenTelemetry's global.
	TracerProvider trace.TracerProvider `optional:"true"`
	MeterProvider  metric.MeterProvider `optional:"true"`
}

// Locker hands out lock handles on the selected store. It's safe for concurrent use.
type Locker struct {
	store  Store
	logger *slog.Logger
	instr  *instruments

	// opened is set once the store opens and cleared as it starts to close; no new store operation starts while it's
	// clear, though one already in flight may still reach the store during or after its close.
	mu     sync.RWMutex
	opened bool
}

// Lock is a handle on one named lock, and its owner: two handles for one name exclude each other, even in one process.
// Making one does no I/O. A handle tracks whether it holds its lock, until its lease's confirmed expiry, measured on
// the monotonic clock from when the acquire or refresh that confirmed it was sent. A handle belongs to one task:
// each concurrent task makes its own.
type Lock struct {
	locker *Locker
	name   string
	ttl    time.Duration
	owner  string

	mu sync.Mutex

	// acquiring is set while an acquire on the handle is in flight, so a second can't race it to the store.
	acquiring bool

	// expiry is when the handle's lease ends, zero when it holds none.
	expiry time.Time
}

// New returns a [Locker] that opens p.Store when the app starts and closes it when the app stops.
func New(p Params) (*Locker, error) {
	instr, err := newInstruments(p.TracerProvider, p.MeterProvider)
	if err != nil {
		return nil, err
	}

	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	l := &Locker{store: p.Store, logger: logger, instr: instr}

	p.Lifecycle.Append(fx.Hook{OnStart: l.open, OnStop: l.close})

	return l, nil
}

// Lock returns a handle on the lock name, leased for ttl at a time, with an owner token of its own. It does no I/O and
// checks nothing: every operation on the handle fails with [ErrInvalidLockName] for a name that is empty, longer than
// 200 bytes or holds a character other than a letter, a digit, "-", "_", "." or ":", and with [ErrInvalidTTL] for a
// TTL under one millisecond.
func (l *Locker) Lock(name string, ttl time.Duration) *Lock {
	return &Lock{locker: l, name: name, ttl: ttl, owner: rand.Text()}
}

// open opens the store.
func (l *Locker) open(ctx context.Context) error {
	if err := l.store.Open(ctx); err != nil {
		return fmt.Errorf("opening lock store: %w", err)
	}

	l.mu.Lock()
	l.opened = true
	l.mu.Unlock()

	return nil
}

// close closes the store, if it's open. Operations after it begins fail with [ErrNotStarted].
func (l *Locker) close(ctx context.Context) error {
	l.mu.Lock()
	opened := l.opened
	l.opened = false
	l.mu.Unlock()

	if !opened {
		return nil
	}

	if err := l.store.Close(ctx); err != nil {
		return fmt.Errorf("closing lock store: %w", err)
	}

	return nil
}

// current returns the store once it's open, or [ErrNotStarted].
func (l *Locker) current() (Store, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	if !l.opened {
		return nil, ErrNotStarted
	}

	return l.store, nil
}

// TryAcquire takes the lock if it's free, reporting whether it did: false with a nil error means another owner holds
// it. A store failure is returned as an error, never as acquired, after one owner-checked release, since the store may
// have taken the name. That release outlives ctx for up to the shorter of the TTL and 5s, so a call can return that
// long after ctx ends. It fails with [ErrAlreadyHeld] when the handle holds the lock, and with [ErrInvalidLockName],
// [ErrInvalidTTL] or [ErrNotStarted] without calling the store.
func (k *Lock) TryAcquire(ctx context.Context) (bool, error) {
	s, err := k.begin()
	if err != nil {
		return false, err
	}

	defer k.end()

	_, err = k.acquire(ctx, s, 0, false)

	if errors.Is(err, ErrNotAcquired) {
		return false, nil
	}

	return err == nil, err
}

// Acquire takes the lock, waiting up to wait for it to be free, polling with a backoff from 50ms to 1s. It returns nil
// once the lock is taken, [ErrNotAcquired] when wait passes first, ctx's error when ctx ends first, and a store failure
// at once. Each store call is bounded by the wait, except with a wait of zero or less, which makes one attempt bounded
// only by ctx; one that fails with its outcome unknown, the wait or ctx ending mid-call included, is followed by one
// owner-checked release, since the store may have taken the name. That release outlives ctx for up to the shorter of
// the TTL and 5s, so a call can return that long after ctx ends. It fails with [ErrAlreadyHeld] when the handle holds
// the lock, and with [ErrInvalidLockName], [ErrInvalidTTL] or [ErrNotStarted] without calling the store.
func (k *Lock) Acquire(ctx context.Context, wait time.Duration) error {
	s, err := k.begin()
	if err != nil {
		return err
	}

	defer k.end()

	_, err = k.acquire(ctx, s, wait, true)

	return err
}

// Refresh resets the lease to its full TTL from now while the handle holds the lock, reporting whether it did. False
// with a nil error means the lease has expired or another owner holds the name, and the handle stops holding; Refresh
// never takes an expired lease back. It fails with [ErrInvalidLockName], [ErrInvalidTTL] or [ErrNotStarted] without
// calling the store.
func (k *Lock) Refresh(ctx context.Context) (bool, error) {
	s, err := k.check()
	if err != nil {
		return false, err
	}

	ok, _, err := k.refresh(ctx, s)

	return ok, err
}

// Release frees the lock while the handle holds it, reporting whether it did: false with a nil error means it had
// expired or another owner holds it, and nothing changed. The handle stops holding whatever the outcome. It fails
// with [ErrInvalidLockName], [ErrInvalidTTL] or [ErrNotStarted] without calling the store.
func (k *Lock) Release(ctx context.Context) (bool, error) {
	s, err := k.check()
	if err != nil {
		return false, err
	}

	return k.release(ctx, s)
}

// check returns the open store once the handle's name and TTL are valid and the [Locker] has started.
func (k *Lock) check() (Store, error) {
	if err := checkName(k.name); err != nil {
		return nil, err
	}

	if k.ttl < minTTL {
		return nil, fmt.Errorf("%w: %s", ErrInvalidTTL, k.ttl)
	}

	return k.locker.current()
}

// begin checks the handle as check does, then claims it for an acquire, failing with [ErrAlreadyHeld] while it holds
// its lock or another acquire on it is in flight. end gives the claim back.
func (k *Lock) begin() (Store, error) {
	s, err := k.check()
	if err != nil {
		return nil, err
	}

	k.mu.Lock()
	defer k.mu.Unlock()

	if k.acquiring || k.heldLocked() {
		return nil, ErrAlreadyHeld
	}

	k.acquiring = true

	return s, nil
}

// end gives back the claim begin took.
func (k *Lock) end() {
	k.mu.Lock()
	k.acquiring = false
	k.mu.Unlock()
}

// heldLocked reports whether the handle holds its lock. The caller holds k.mu.
func (k *Lock) heldLocked() bool {
	return !k.expiry.IsZero() && time.Now().Before(k.expiry)
}

// setExpiry records when the handle's lease ends, zero for none.
func (k *Lock) setExpiry(expiry time.Time) {
	k.mu.Lock()
	k.expiry = expiry
	k.mu.Unlock()
}

// attempt is what an acquire reports beside its outcome: when the store call that decided it was sent, and whether a
// failed store call left the outcome unknown, since the store may have taken the name.
type attempt struct {
	sent    time.Time
	unknown bool
}

// acquire takes the lock on s, inside an acquire span, returning when the acquire that took it was sent. When a store
// call fails with its outcome unknown, the store may have taken the name, so acquire makes one owner-checked release
// before returning, through finish. With poll set, it retries until wait passes, as [Lock.Acquire]
// documents, each store call bounded by the wait; without, it tries once. A refused or timed-out attempt fails with
// [ErrNotAcquired]. A context that has already ended reaches no store.
func (k *Lock) acquire(ctx context.Context, s Store, wait time.Duration, poll bool) (time.Time, error) {
	var a attempt

	err := k.locker.instr.acquire(ctx, k.name, func(ctx context.Context) (outcome, error) {
		if !poll {
			return k.try(ctx, ctx, s, &a)
		}

		return k.poll(ctx, s, wait, &a)
	})

	if a.unknown {
		_ = k.finish(ctx, s)
	}

	return a.sent, err
}

// poll tries to take the lock on s until wait passes, sleeping a jittered, doubling backoff between tries, never past
// the wait, and bounding each store call by it.
func (k *Lock) poll(ctx context.Context, s Store, wait time.Duration, a *attempt) (outcome, error) {
	deadline := time.Now().Add(wait)
	callCtx := ctx

	if wait > 0 {
		var cancel context.CancelFunc

		callCtx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}

	for delay := initialDelay; ; delay = min(2*delay, maxDelay) {
		o, err := k.try(ctx, callCtx, s, a)

		if o != outcomeHeld {
			return o, err
		}

		remaining := time.Until(deadline)

		if remaining <= 0 {
			return outcomeTimeout, ErrNotAcquired
		}

		if err = sleep(ctx, min(jittered(delay), remaining)); err != nil {
			return outcomeCancelled, err
		}

		// A sleep that ran to the deadline leaves no time for a call, which would only fail as the deadline passes.
		if time.Until(deadline) <= 0 {
			return outcomeTimeout, ErrNotAcquired
		}
	}
}

// try makes one store acquire on callCtx, which ends no later than ctx, recording the attempt in a. A refusal is
// outcome held with [ErrNotAcquired]; a context that has already ended reaches no store.
func (k *Lock) try(ctx, callCtx context.Context, s Store, a *attempt) (outcome, error) {
	if err := ctx.Err(); err != nil {
		return outcomeCancelled, err
	}

	if callCtx.Err() != nil {
		return outcomeTimeout, ErrNotAcquired
	}

	a.sent = time.Now()

	ok, err := s.Acquire(callCtx, k.name, k.owner, k.ttl)
	if err != nil {
		a.unknown = true

		return k.acquireFailed(ctx, callCtx, err)
	}

	if !ok {
		return outcomeHeld, ErrNotAcquired
	}

	k.setExpiry(a.sent.Add(k.ttl))

	return outcomeAcquired, nil
}

// acquireFailed classifies a store acquire that failed with err by which context has ended, whatever err says, since a
// store client may report a context's end as its own error (a socket's i/o timeout): cancelled, matching ctx's error,
// when ctx ended; a timeout, as ErrNotAcquired, when the wait's callCtx ended; and an error otherwise.
func (k *Lock) acquireFailed(ctx, callCtx context.Context, err error) (outcome, error) {
	wrapped := fmt.Errorf("acquiring lock %s: %w", k.name, err)

	switch {
	case ctx.Err() != nil:
		if !errors.Is(err, ctx.Err()) {
			wrapped = fmt.Errorf("acquiring lock %s: %w: %w", k.name, ctx.Err(), err)
		}

		return outcomeCancelled, wrapped
	case callCtx.Err() != nil:
		// A store error other than the deadline itself stays beside ErrNotAcquired, so a hung store isn't taken for
		// a busy name.
		if errors.Is(err, callCtx.Err()) {
			return outcomeTimeout, ErrNotAcquired
		}

		return outcomeTimeout, fmt.Errorf("acquiring lock %s: %w: %w", k.name, ErrNotAcquired, err)
	default:
		return outcomeError, wrapped
	}
}

// refresh refreshes the lease on s, inside a refresh span, returning when the refresh was sent. A confirmed refresh
// moves the handle's expiry; a refused one clears it.
func (k *Lock) refresh(ctx context.Context, s Store) (bool, time.Time, error) {
	sent := time.Now()

	ok, err := k.locker.instr.span(ctx, spanRefresh, k.name, func(ctx context.Context) (bool, error) {
		ok, err := s.Refresh(ctx, k.name, k.owner, k.ttl)
		if err != nil {
			return false, fmt.Errorf("refreshing lock %s: %w", k.name, err)
		}

		return ok, nil
	})

	switch {
	case err != nil:
	case ok:
		k.setExpiry(sent.Add(k.ttl))
	default:
		k.setExpiry(time.Time{})
	}

	return ok, sent, err
}

// release releases the lease on s, inside a release span, and clears the handle's expiry whatever the outcome.
func (k *Lock) release(ctx context.Context, s Store) (bool, error) {
	defer k.setExpiry(time.Time{})

	return k.locker.instr.span(ctx, spanRelease, k.name, func(ctx context.Context) (bool, error) {
		ok, err := s.Release(ctx, k.name, k.owner)
		if err != nil {
			return false, fmt.Errorf("releasing lock %s: %w", k.name, err)
		}

		return ok, nil
	})
}

// checkName returns [ErrInvalidLockName] for a name that is empty, longer than maxNameLength bytes, or holds anything
// but ASCII letters, digits, "-", "_", "." and ":".
func checkName(name string) error {
	if name == "" || len(name) > maxNameLength {
		return fmt.Errorf("%w: %q", ErrInvalidLockName, name)
	}

	for _, r := range name {
		if r != ':' && !plainRune(r) {
			return fmt.Errorf("%w: %q", ErrInvalidLockName, name)
		}
	}

	return nil
}

// jittered returns d varied by up to a fifth either way, never over maxDelay.
func jittered(d time.Duration) time.Duration {
	//nolint:gosec // Spreading waiters' polls needs no unpredictability.
	return min(time.Duration(float64(d)*(1-jitter+2*jitter*mathrand.Float64())), maxDelay)
}

// sleep waits for d, or returns ctx's error once ctx ends first.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
