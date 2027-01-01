package locktest

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/lock"
)

// The timings the suite's cases use: a short TTL for the leases a case waits out, a long one for leases that must
// outlast the case, how long a case waits for a short lease to expire and how often it polls meanwhile, and how soon a
// call with a cancelled context must return.
const (
	shortTTL     = 300 * time.Millisecond
	longTTL      = time.Minute
	expiryWait   = 10 * time.Second
	expiryPoll   = 20 * time.Millisecond
	promptReturn = time.Second
)

// storeWait bounds every call to the store, opening and closing it included, so a store that never answers fails the
// case, naming the call, rather than hanging the test binary.
const storeWait = 5 * time.Second

// heldTTL is the first lease the held-name case takes, and how long after refreshing it the case checks the name is
// still held: long enough for the case's calls before the refresh to reach a store with slow round trips.
const heldTTL = time.Second

// racers is how many owners race for one name in the racing cases.
const racers = 16

// conformanceCase is one case of the contract, run as a subtest under its name on the store the subtest opened.
type conformanceCase struct {
	name string
	run  func(t *testing.T, o *openedStore)
}

// onStore adapts a case that only uses the opened store.
func onStore(run func(t *testing.T, s lock.Store)) func(t *testing.T, o *openedStore) {
	return func(t *testing.T, o *openedStore) { run(t, o.store) }
}

// cases returns the contract [Conformance] checks, in the order it runs it.
func cases() []conformanceCase {
	return []conformanceCase{
		{"a free name is acquired", onStore(freeNameIsAcquired)},
		{"re-acquiring by the holder resets the TTL", onStore(reacquiringResetsTTL)},
		{"a held name is not taken by another owner", onStore(heldNameIsNotTaken)},
		{"an expired lease can be taken", onStore(expiredLeaseCanBeTaken)},
		{"refresh and release by a non-owner change nothing", onStore(nonOwnerChangesNothing)},
		{"refresh never takes back an expired or free name", onStore(refreshNeverRetakes)},
		{"a stale release leaves the new owner holding", onStore(staleReleaseLeavesNewOwner)},
		{"racing owners give one winner", onStore(racingOwnersGiveOneWinner)},
		{"racing owners give one winner for an expired lease", onStore(racingOwnersGiveOneWinnerForExpired)},
		{"names are independent", onStore(namesAreIndependent)},
		{"a cancelled context returns promptly", onStore(cancelledContextReturnsPromptly)},
		{"a closed store opens again and works", closedStoreReopens},
	}
}

// Conformance runs lock's [lock.Store] contract against the store open returns, as subtests of t, one per case,
// so a failure names the case it broke:
//
//   - a free name is acquired;
//   - re-acquiring a name by its holder succeeds, and the name is still held a second after that re-acquire was sent,
//     past the end of its first, one-second lease;
//   - a held name isn't taken by another owner, and is still held a second after its holder's refresh of a one-second
//     lease to a minute was sent;
//   - an expired lease can be taken;
//   - refresh and release by a non-owner change nothing;
//   - refresh never takes back an expired or free name;
//   - a release by an owner whose lease expired and was re-taken leaves the new owner holding;
//   - owners racing for one name give exactly one winner, whether it was free or its lease had expired;
//   - names are independent;
//   - a call with a cancelled context returns within a second;
//   - a store opened, closed and opened again acquires a free name, as when an app starts again.
//
// Each subtest calls open with its own [testing.T], opens the store and closes it when the subtest ends; open must
// return a store, not nil.
// [lock.Store.Open] gets a context that ends as soon as Open returns, as an app's start context does, so a store must
// not keep it for its calls. Every call whose context hasn't ended, Open and [lock.Store.Close] included, must return
// within 5s, without error or panic, or the case fails naming the call. Close may run while a call the
// cancelled-context case left behind is still in flight, so a Close that waits for calls in flight must not wait on one
// blocked by its ended context. Lock names and owners are random and fresh in every subtest, so the suite can run
// against stores over a backend shared with other tests, or in parallel with itself. Cases that wait for a lease to
// expire use TTLs of 300ms and poll for the expiry for up to 10s, so a store adding latency passes; expiry must follow
// the store's own clock. The re-acquire and held-name cases check a name is still held a second after a call extending
// it to a minute was sent, timed on the caller's clock. Subtests run one after another and finish before Conformance
// returns.
func Conformance(t *testing.T, open func(t *testing.T) lock.Store) {
	t.Helper()

	for _, c := range cases() {
		t.Run(c.name, func(t *testing.T) {
			c.run(t, openStore(t, open))
		})
	}
}

// openedStore is a store a subtest opened, and whether it's open now, so the subtest's cleanup closes it only then.
type openedStore struct {
	store  lock.Store
	isOpen bool
}

// openStore opens the store open returns and closes it, while it's open, when t ends, failing t, naming the step, when
// open returns nil.
func openStore(t *testing.T, open func(t *testing.T) lock.Store) *openedStore {
	t.Helper()

	s := open(t)
	require.NotNil(t, s, "locktest: open returned no store")

	o := &openedStore{store: s}

	o.open(t, "opening")

	t.Cleanup(func() {
		if o.isOpen {
			o.close(t, "closing")
		}
	})

	return o
}

// open opens o's store, on a context that ends when Open returns, failing t, naming step, when Open errors, panics or
// doesn't return within storeWait.
func (o *openedStore) open(t *testing.T, step string) {
	t.Helper()

	var openErr error

	// Open's context ends when Open returns, as fx's start context does once the app has started.
	openCtx, cancel := context.WithCancel(t.Context())
	callErr := callWithin(storeWait, func() { openErr = o.store.Open(openCtx) })

	cancel()

	if callErr != nil {
		require.FailNow(t, "locktest: "+step+" the store", "Open %v", callErr)
	}

	require.NoError(t, openErr, "locktest: %s the store", step)

	o.isOpen = true
}

// close closes o's store, failing t, naming step, when Close errors, panics or doesn't return within storeWait. A call
// left behind by the cancelled-context case may still be running when the store closes, so a store whose Close waits
// for it fails the case too.
func (o *openedStore) close(t *testing.T, step string) {
	t.Helper()

	o.isOpen = false

	var closeErr error

	if err := callWithin(
		storeWait,
		func() { closeErr = o.store.Close(context.WithoutCancel(t.Context())) },
	); err != nil {
		assert.Failf(t, "locktest: "+step+" the store", "Close %v", err)

		return
	}

	assert.NoError(t, closeErr, "locktest: %s the store", step)
}

// callWithin runs fn in a goroutine of its own and returns an error saying what went wrong when fn panics, carrying the
// panic's value and stack, exits its goroutine without returning ([runtime.Goexit]), or doesn't return within d, so the
// caller fails the case naming the step rather than the binary crashing or hanging. A call that doesn't return is left
// behind, still running.
func callWithin(d time.Duration, fn func()) error {
	done := make(chan error, 1)

	go func() {
		returned := false

		defer func() {
			switch r := recover(); {
			case r != nil:
				done <- fmt.Errorf("panicked: %v\n%s", r, debug.Stack())
			case !returned:
				done <- errors.New("exited without returning")
			default:
				done <- nil
			}
		}()

		fn()

		returned = true
	}()

	select {
	case err := <-done:
		return err
	case <-time.After(d):
		return fmt.Errorf("didn't return within %s", d)
	}
}

// closedStoreReopens checks a store closed and opened again, as an app stopped and started again opens it, acquires a
// free name.
func closedStoreReopens(t *testing.T, o *openedStore) {
	o.close(t, "closing")

	if t.Failed() {
		return
	}

	o.open(t, "reopening")

	assert.True(t, acquire(t, o.store, newName(), newOwner(), longTTL), "acquiring a free name after reopening")
}

// freeNameIsAcquired checks a name nobody holds is acquired.
func freeNameIsAcquired(t *testing.T, s lock.Store) {
	assert.True(t, acquire(t, s, newName(), newOwner(), longTTL), "acquiring a free name")
}

// reacquiringResetsTTL checks a holder acquiring its name again succeeds and keeps the name past its first lease: the
// name must still be the holder's heldTTL after the re-acquire of its heldTTL lease for longTTL was sent, so a
// re-acquire that doesn't reset the TTL fails the case. Timed on the caller's clock, as [heldNameIsNotTaken] is, and
// for the same reasons.
func reacquiringResetsTTL(t *testing.T, s lock.Store) {
	name, owner := newName(), newOwner()

	require.True(t, acquire(t, s, name, owner, heldTTL), "acquiring a free name")

	sent := time.Now()

	require.True(t, acquire(t, s, name, owner, longTTL), "re-acquiring a name by its holder")

	time.Sleep(time.Until(sent.Add(heldTTL)))

	assert.False(t, acquire(t, s, name, newOwner(), longTTL),
		"another owner took the name %s after its holder re-acquired it for %s, so re-acquiring didn't reset the TTL",
		heldTTL, longTTL)
}

// heldNameIsNotTaken checks another owner can't take a held name, and a refresh keeps it for the TTL it asked: the name
// must still be the holder's heldTTL after the refresh of its heldTTL lease to longTTL was sent, so a refresh that
// doesn't extend the lease, or a store whose leases last under heldTTL of a minute's TTL, fails the case. That wait is
// timed on the caller's clock, not the store's, since a store that scales every TTL down would expire a sentinel name
// early too. heldTTL leaves room for the calls before the refresh to reach a slow store, and the wait is heldTTL
// against longTTL, so a slow store still passes.
func heldNameIsNotTaken(t *testing.T, s lock.Store) {
	name, owner := newName(), newOwner()

	require.True(t, acquire(t, s, name, owner, heldTTL), "acquiring a free name")
	assert.False(t, acquire(t, s, name, newOwner(), longTTL), "another owner acquiring a held name")

	sent := time.Now()

	require.True(t, refresh(t, s, name, owner), "the holder refreshing its lease")

	time.Sleep(time.Until(sent.Add(heldTTL)))

	assert.False(t, acquire(t, s, name, newOwner(), longTTL),
		"another owner took the name %s after the holder refreshed it for %s", heldTTL, longTTL)
	assert.True(t, refresh(t, s, name, owner), "the holder refreshing its lease after another owner tried")
}

// expiredLeaseCanBeTaken checks another owner takes a name once its lease expires, and then holds it.
func expiredLeaseCanBeTaken(t *testing.T, s lock.Store) {
	name, next := newName(), newOwner()

	require.True(t, acquire(t, s, name, newOwner(), shortTTL), "acquiring a free name")

	awaitAcquire(t, s, name, next)

	assert.True(t, refresh(t, s, name, next), "the new owner refreshing the lease it took")
}

// nonOwnerChangesNothing checks a refresh and a release by an owner that doesn't hold a name report false and leave
// the holder holding.
func nonOwnerChangesNothing(t *testing.T, s lock.Store) {
	name, owner, other := newName(), newOwner(), newOwner()

	require.True(t, acquire(t, s, name, owner, longTTL), "acquiring a free name")
	assert.False(t, refresh(t, s, name, other), "a non-owner refreshing a held name")
	assert.False(t, release(t, s, name, other), "a non-owner releasing a held name")
	assert.False(t, acquire(t, s, name, newOwner(), longTTL),
		"another owner acquiring the name after a non-owner refreshed and released it")
	assert.True(t, refresh(t, s, name, owner), "the holder refreshing its lease after a non-owner's calls")
}

// refreshNeverRetakes checks a refresh of a free name, or of a lease that has expired, reports false and leaves the
// name free for another owner. A sentinel name taken just after the lease, for as long, tells when it has expired
// without touching the name itself.
func refreshNeverRetakes(t *testing.T, s lock.Store) {
	free := newName()

	assert.False(t, refresh(t, s, free, newOwner()), "refreshing a free name")
	assert.True(t, acquire(t, s, free, newOwner(), longTTL), "another owner acquiring a name refreshed while free")

	name, sentinel, owner := newName(), newName(), newOwner()

	require.True(t, acquire(t, s, name, owner, shortTTL), "acquiring a free name")
	require.True(t, acquire(t, s, sentinel, owner, shortTTL), "acquiring the sentinel name")

	awaitExpiry(t, s, sentinel)

	assert.False(t, refresh(t, s, name, owner), "refreshing an expired lease")
	assert.True(t, acquire(t, s, name, newOwner(), longTTL), "another owner acquiring a name whose expired lease was "+
		"refreshed")
}

// staleReleaseLeavesNewOwner checks an owner whose lease expired and was taken by another can't release the new
// owner's lease.
func staleReleaseLeavesNewOwner(t *testing.T, s lock.Store) {
	name, stale, next := newName(), newOwner(), newOwner()

	require.True(t, acquire(t, s, name, stale, shortTTL), "acquiring a free name")

	awaitAcquire(t, s, name, next)

	assert.False(t, release(t, s, name, stale), "the old owner releasing after its lease expired and was re-taken")
	assert.False(t, acquire(t, s, name, newOwner(), longTTL), "another owner acquiring the name after a stale release")
	assert.True(t, refresh(t, s, name, next), "the new owner refreshing its lease after a stale release")
}

// racingOwnersGiveOneWinner checks owners acquiring one free name at once give exactly one winner, and no errors.
func racingOwnersGiveOneWinner(t *testing.T, s lock.Store) {
	race(t, s, newName(), "a free name")
}

// racingOwnersGiveOneWinnerForExpired checks owners taking over one expired lease at once give exactly one winner, and
// no errors. A store can insert a free name atomically and still read an expired lease and take it in two steps, so
// that every owner that read it wins. A sentinel name taken just after the lease, for as long, tells when it has
// expired without touching the name itself.
func racingOwnersGiveOneWinnerForExpired(t *testing.T, s lock.Store) {
	name, sentinel, owner := newName(), newName(), newOwner()

	require.True(t, acquire(t, s, name, owner, shortTTL), "acquiring a free name")
	require.True(t, acquire(t, s, sentinel, owner, shortTTL), "acquiring the sentinel name")

	awaitExpiry(t, s, sentinel)

	race(t, s, name, "an expired lease")
}

// race has racers owners acquire name at once, and checks exactly one wins, with no errors. what says what they race
// for.
func race(t *testing.T, s lock.Store, name, what string) {
	t.Helper()

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		winners int
		errs    []error
	)

	for range racers {
		wg.Go(func() {
			ok, err := tryAcquire(t, s, name, newOwner(), longTTL)

			mu.Lock()
			defer mu.Unlock()

			if err != nil {
				errs = append(errs, err)
			}

			if ok {
				winners++
			}
		})
	}

	wg.Wait()

	assert.Empty(t, errs, "owners racing for %s", what)
	assert.Equal(t, 1, winners, "winners among %d owners racing for %s", racers, what)
}

// namesAreIndependent checks holding or releasing one name has no effect on another.
func namesAreIndependent(t *testing.T, s lock.Store) {
	first, second, owner, other := newName(), newName(), newOwner(), newOwner()

	require.True(t, acquire(t, s, first, owner, longTTL), "acquiring a free name")
	assert.True(
		t,
		acquire(t, s, second, other, longTTL),
		"another owner acquiring a second name while the first is held",
	)
	assert.True(t, release(t, s, first, owner), "the holder releasing the first name")
	assert.False(t, acquire(t, s, second, newOwner(), longTTL),
		"another owner acquiring the second name after the first was released")
	assert.True(
		t,
		acquire(t, s, first, newOwner(), longTTL),
		"another owner acquiring the first name after its release",
	)
}

// cancelledContextReturnsPromptly checks each operation given a cancelled context returns within promptReturn,
// whatever it reports, failing the case, naming the operation, for one that doesn't.
func cancelledContextReturnsPromptly(t *testing.T, s lock.Store) {
	name, owner := newName(), newOwner()

	require.True(t, acquire(t, s, name, owner, longTTL), "acquiring a free name")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	ops := []struct {
		name string
		call func() (bool, error)
	}{
		{"Acquire", func() (bool, error) { return s.Acquire(ctx, newName(), newOwner(), longTTL) }},
		{"Refresh", func() (bool, error) { return s.Refresh(ctx, name, owner, longTTL) }},
		{"Release", func() (bool, error) { return s.Release(ctx, name, owner) }},
	}

	for _, op := range ops {
		if err := callWithin(promptReturn, func() { _, _ = op.call() }); err != nil {
			assert.Failf(t, "call with a cancelled context", "%s with a cancelled context %v", op.name, err)
		}
	}
}

// awaitExpiry waits for name's lease to expire, taking it for another owner as soon as it's free, and stops t after
// expiryWait.
func awaitExpiry(t *testing.T, s lock.Store, name string) {
	t.Helper()

	awaitAcquire(t, s, name, newOwner())
}

// awaitAcquire polls for owner to acquire name, and stops t unless it does within expiryWait, so a lease that never
// expires fails the case once, not again in every check that follows.
func awaitAcquire(t *testing.T, s lock.Store, name, owner string) {
	t.Helper()

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		ok, err := tryAcquire(t, s, name, owner, longTTL)
		require.NoError(c, err, "acquiring a name once its lease expires")
		assert.True(c, ok, "acquiring a name once its lease expires")
	}, expiryWait, expiryPoll, "the lease on %q never expired", name)
}

// acquire calls [lock.Store.Acquire], failing t on an error.
func acquire(t *testing.T, s lock.Store, name, owner string, ttl time.Duration) bool {
	t.Helper()

	ok, err := tryAcquire(t, s, name, owner, ttl)
	require.NoError(t, err, "acquiring %q", name)

	return ok
}

// tryAcquire calls [lock.Store.Acquire] within storeWait.
func tryAcquire(t *testing.T, s lock.Store, name, owner string, ttl time.Duration) (bool, error) {
	t.Helper()

	return storeCall("Acquire", func() (bool, error) { return s.Acquire(t.Context(), name, owner, ttl) })
}

// storeCall runs call, the store's method op, and returns what it reports, or an error naming op when it panics, exits
// its goroutine or doesn't return within storeWait.
func storeCall(op string, call func() (bool, error)) (bool, error) {
	var (
		ok  bool
		err error
	)

	if callErr := callWithin(storeWait, func() { ok, err = call() }); callErr != nil {
		return false, fmt.Errorf("%s %w", op, callErr)
	}

	return ok, err
}

// refresh calls [lock.Store.Refresh] for longTTL, failing t on an error.
func refresh(t *testing.T, s lock.Store, name, owner string) bool {
	t.Helper()

	ok, err := storeCall("Refresh", func() (bool, error) { return s.Refresh(t.Context(), name, owner, longTTL) })
	require.NoError(t, err, "refreshing %q", name)

	return ok
}

// release calls [lock.Store.Release], failing t on an error.
func release(t *testing.T, s lock.Store, name, owner string) bool {
	t.Helper()

	ok, err := storeCall("Release", func() (bool, error) { return s.Release(t.Context(), name, owner) })
	require.NoError(t, err, "releasing %q", name)

	return ok
}

// newName returns a lock name no other case or run uses.
func newName() string {
	return "locktest:" + rand.Text()
}

// newOwner returns an owner token no other case or run uses.
func newOwner() string {
	return rand.Text()
}
