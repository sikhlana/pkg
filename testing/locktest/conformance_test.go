package locktest_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/lock"
	"go.saifmahmud.name/pkg/testing/locktest"
)

// brokenEnv names the broken store TestConformanceFailsBrokenStores runs the suite against itself, in the subprocess
// each of its subtests starts, one of brokenStore's kinds.
const brokenEnv = "LOCKTEST_BROKEN_STORE"

// lag is what the laggy stores add before and after every call, a 160ms round trip.
const lag = 80 * time.Millisecond

// rerunTimeout bounds each re-run of the test binary, well under go test's own timeout.
const rerunTimeout = time.Minute

func TestConformanceLocal(t *testing.T) {
	locktest.Conformance(t, func(*testing.T) lock.Store { return &lock.Local{} })
}

func TestConformanceSharedStore(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("runs the suite twice; skipped under -short")
	}

	shared := &lock.Local{}

	for _, run := range []string{"first", "second"} {
		t.Run(run, func(t *testing.T) {
			t.Parallel()

			locktest.Conformance(t, func(*testing.T) lock.Store { return &sharedStore{Local: shared} })
		})
	}
}

func TestConformanceSlowStore(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the suite with 20ms added to every call; skipped under -short")
	}

	locktest.Conformance(t, func(*testing.T) lock.Store {
		return &slowStore{inner: &lock.Local{}, before: 20 * time.Millisecond}
	})
}

func TestConformanceLaggyStore(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the suite with 80ms added before and after every call; skipped under -short")
	}

	locktest.Conformance(t, func(*testing.T) lock.Store {
		return &slowStore{inner: &lock.Local{}, before: lag, after: lag}
	})
}

func TestConformanceFailsBrokenStores(t *testing.T) {
	t.Parallel()

	if kind := os.Getenv(brokenEnv); kind != "" {
		locktest.Conformance(t, func(t *testing.T) lock.Store { return brokenStore(t, kind) })

		return
	}

	if testing.Short() {
		t.Skip("re-runs the test binary; skipped under -short")
	}

	tests := []struct {
		name     string
		kind     string
		only     string
		fails    string
		mentions string
		absent   string
	}{
		{
			name:     "release ignoring the owner",
			kind:     "release",
			fails:    "a_stale_release_leaves_the_new_owner_holding",
			mentions: "the old owner releasing after its lease expired and was re-taken",
		},
		{
			name:     "blocking on a cancelled context",
			kind:     "blocking",
			fails:    "a_cancelled_context_returns_promptly",
			mentions: "with a cancelled context didn't return within",
		},
		{
			name:     "refresh not extending the lease",
			kind:     "noextend",
			fails:    "a_held_name_is_not_taken_by_another_owner",
			mentions: "after the holder refreshed it",
		},
		{
			name:     "refresh leasing a hundredth of its TTL",
			kind:     "short",
			fails:    "a_held_name_is_not_taken_by_another_owner",
			mentions: "after the holder refreshed it",
		},
		{
			name:     "re-acquire not resetting the TTL",
			kind:     "noreset",
			fails:    "re-acquiring_by_the_holder_resets_the_TTL",
			mentions: "so re-acquiring didn't reset the TTL",
		},
		{
			name:     "re-acquire not resetting the TTL, behind 160ms round trips",
			kind:     "noreset-laggy",
			only:     "re-acquiring_by_the_holder_resets_the_TTL",
			fails:    "re-acquiring_by_the_holder_resets_the_TTL",
			mentions: "so re-acquiring didn't reset the TTL",
		},
		{
			name:     "close waiting for a call left blocked",
			kind:     "draining",
			fails:    "a_cancelled_context_returns_promptly",
			mentions: "Close didn't return within",
		},
		{
			name:     "open never returning",
			kind:     "unreachable",
			only:     "a_free_name_is_acquired",
			fails:    "a_free_name_is_acquired",
			mentions: "Open didn't return within",
		},
		{
			name:     "open panicking",
			kind:     "panicking",
			only:     "a_free_name_is_acquired",
			fails:    "a_free_name_is_acquired",
			mentions: "Open panicked: unreachable store",
		},
		{
			name:     "open exiting its goroutine",
			kind:     "goexit",
			only:     "a_free_name_is_acquired",
			fails:    "a_free_name_is_acquired",
			mentions: "Open exited without returning",
		},
		{
			name:     "open returning no store",
			kind:     "nilstore",
			only:     "a_free_name_is_acquired",
			fails:    "a_free_name_is_acquired",
			mentions: "locktest: open returned no store",
			absent:   "nil pointer dereference",
		},
		{
			name:     "a closed store failing once opened again",
			kind:     "noreopen",
			only:     "a_closed_store_opens_again_and_works",
			fails:    "a_closed_store_opens_again_and_works",
			mentions: "store closed for good",
		},
		{
			name:     "store keeping open's context",
			kind:     "keepsctx",
			only:     "a_free_name_is_acquired",
			fails:    "a_free_name_is_acquired",
			mentions: "context canceled",
		},
		{
			name:     "an unknown kind",
			kind:     "unknown",
			only:     "a_free_name_is_acquired",
			fails:    "a_free_name_is_acquired",
			mentions: "unknown broken store",
			absent:   "FailNow on a parent test",
		},
		{
			name:     "leases never expiring",
			kind:     "immortal",
			only:     "an_expired_lease_can_be_taken",
			fails:    "an_expired_lease_can_be_taken",
			mentions: "never expired",
			absent:   "the new owner refreshing the lease it took",
		},
		{
			name:     "release by a non-owner leaving the store locked",
			kind:     "leaky",
			only:     "refresh_and_release_by_a_non-owner_change_nothing",
			fails:    "refresh_and_release_by_a_non-owner_change_nothing",
			mentions: "Acquire didn't return within",
			absent:   "test timed out",
		},
		{
			name:     "a stale release leaving the store locked",
			kind:     "leaky",
			only:     "a_stale_release_leaves_the_new_owner_holding",
			fails:    "a_stale_release_leaves_the_new_owner_holding",
			mentions: "Acquire didn't return within",
			absent:   "test timed out",
		},
		{
			name:     "acquire waiting for a held name, raced",
			kind:     "waiting",
			only:     "racing_owners_give_one_winner",
			fails:    "racing_owners_give_one_winner",
			mentions: "Acquire didn't return within",
			absent:   "test timed out",
		},
		{
			name:     "taking an expired lease in two steps",
			kind:     "takeover",
			fails:    "racing_owners_give_one_winner_for_an_expired_lease",
			mentions: "racing for an expired lease",
			absent:   "--- FAIL: TestConformanceFailsBrokenStores/racing_owners_give_one_winner (",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			out := rerunBroken(t, tt.kind, tt.only)

			assert.Contains(t, out, "--- FAIL: TestConformanceFailsBrokenStores/"+tt.fails)

			if tt.mentions != "" {
				assert.Contains(t, out, tt.mentions)
			}

			if tt.absent != "" {
				assert.NotContains(t, out, tt.absent, "the re-run's output")
			}
		})
	}
}

// rerunBroken re-runs TestConformanceFailsBrokenStores against the broken store kind names, only the subtest only
// names when it's set, and returns its output, failing t unless the run fails within rerunTimeout.
func rerunBroken(t *testing.T, kind, only string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), rerunTimeout)
	defer cancel()

	run := "^TestConformanceFailsBrokenStores$"

	if only != "" {
		run += "/^" + only + "$"
	}

	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run="+run, "-test.v", "-test.count=1",
		"-test.timeout="+rerunTimeout.String())

	cmd.Env = append(os.Environ(), brokenEnv+"="+kind)

	out, err := cmd.CombinedOutput()

	require.NoError(t, ctx.Err(), "the re-run didn't finish within %s:\n%s", rerunTimeout, out)
	require.Error(t, err, "the suite passed a %s store:\n%s", kind, out)

	return string(out)
}

// brokenStore returns the broken store kind names, failing t for an unknown kind.
func brokenStore(t *testing.T, kind string) lock.Store {
	t.Helper()

	switch kind {
	case "release":
		return &releaseIgnoringOwner{}
	case "blocking":
		return &blockingStore{}
	case "immortal":
		return &immortalStore{}
	case "noextend":
		return &noExtendStore{}
	case "short":
		return &shortLeaseStore{}
	case "draining":
		return &drainingStore{}
	case "unreachable":
		return &unreachableStore{}
	case "panicking":
		return &panickingStore{}
	case "goexit":
		return &goexitStore{}
	case "nilstore":
		return nil
	case "noreopen":
		return &closedForGoodStore{}
	case "keepsctx":
		return &openContextStore{}
	case "noreset":
		return &noResetStore{}
	case "noreset-laggy":
		return &slowStore{inner: &noResetStore{}, before: lag, after: lag}
	case "leaky":
		return &leakyStore{}
	case "waiting":
		return &waitingStore{}
	case "takeover":
		return &takeoverStore{rows: map[string]lease{}}
	default:
		require.FailNow(t, "unknown broken store", "%s=%q", brokenEnv, kind)

		return nil
	}
}

// leakyStore is a store: a [lock.Local] behind a mutex, whose Release by an owner that doesn't hold the name returns
// without unlocking it, so the next call never returns.
type leakyStore struct {
	lock.Local

	mu sync.Mutex
}

func (s *leakyStore) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.Local.Acquire(ctx, name, owner, ttl)
}

func (s *leakyStore) Release(ctx context.Context, name, owner string) (bool, error) {
	s.mu.Lock()

	released, err := s.Local.Release(ctx, name, owner)

	if released {
		s.mu.Unlock()
	}

	return released, err
}

// waitingStore is a store: a [lock.Local] whose Acquire waits for a held name to be free, as a database's blocking lock
// call does, rather than reporting it held.
type waitingStore struct {
	lock.Local
}

func (s *waitingStore) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	for {
		if ok, err := s.Local.Acquire(ctx, name, owner, ttl); ok || err != nil {
			return ok, err
		}

		if err := pause(ctx, 10*time.Millisecond); err != nil {
			return false, err
		}
	}
}

// lease is one row of a takeoverStore.
type lease struct {
	owner  string
	expiry time.Time
}

// takeoverStore is a store over a table of its own that keeps the contract but for one race: it takes a free name in
// one step, but an expired lease in two, as a SQL store does that reads the expiry and then updates the row by name
// alone. Two owners that read one expired lease both take it.
type takeoverStore struct {
	mu   sync.Mutex
	rows map[string]lease
}

func (*takeoverStore) Open(context.Context) error {
	return nil
}

func (s *takeoverStore) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	s.mu.Lock()

	row, leased := s.rows[name]

	if !leased || row.owner == owner {
		s.rows[name] = lease{owner: owner, expiry: time.Now().Add(ttl)}
	}

	s.mu.Unlock()

	switch {
	case !leased || row.owner == owner:
		return true, nil
	case time.Now().Before(row.expiry):
		return false, nil
	}

	// The round trip between the two statements.
	if err := pause(ctx, 20*time.Millisecond); err != nil {
		return false, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.rows[name] = lease{owner: owner, expiry: time.Now().Add(ttl)}

	return true, nil
}

func (s *takeoverStore) Refresh(_ context.Context, name, owner string, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.holds(name, owner) {
		return false, nil
	}

	s.rows[name] = lease{owner: owner, expiry: time.Now().Add(ttl)}

	return true, nil
}

func (s *takeoverStore) Release(_ context.Context, name, owner string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.holds(name, owner) {
		return false, nil
	}

	delete(s.rows, name)

	return true, nil
}

func (*takeoverStore) Close(context.Context) error {
	return nil
}

// holds reports whether owner holds name's lease and it hasn't expired. Call it with mu held.
func (s *takeoverStore) holds(name, owner string) bool {
	row := s.rows[name]

	return row.owner == owner && time.Now().Before(row.expiry)
}

// sharedStore is a store over a [lock.Local] it shares with other stores, which it doesn't own, so its Close leaves
// the Local open.
type sharedStore struct {
	*lock.Local
}

func (*sharedStore) Close(context.Context) error {
	return nil
}

// errClosedForGood is what closedForGoodStore's calls fail with once it has been closed.
var errClosedForGood = errors.New("store closed for good")

// closedForGoodStore is a store: a [lock.Local] whose calls fail once it has been closed, opened again or not.
type closedForGoodStore struct {
	lock.Local

	closed atomic.Bool
}

func (s *closedForGoodStore) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	if s.closed.Load() {
		return false, errClosedForGood
	}

	return s.Local.Acquire(ctx, name, owner, ttl)
}

func (s *closedForGoodStore) Close(context.Context) error {
	s.closed.Store(true)

	return nil
}

// slowStore is a store over inner, whose calls wait before before reaching it and after after it replies, as a
// store's request and reply would, returning early with the context's error once it ends.
type slowStore struct {
	inner  lock.Store
	before time.Duration
	after  time.Duration
}

func (*slowStore) Open(context.Context) error {
	return nil
}

func (s *slowStore) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	return s.call(ctx, func() (bool, error) { return s.inner.Acquire(ctx, name, owner, ttl) })
}

func (s *slowStore) Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	return s.call(ctx, func() (bool, error) { return s.inner.Refresh(ctx, name, owner, ttl) })
}

func (s *slowStore) Release(ctx context.Context, name, owner string) (bool, error) {
	return s.call(ctx, func() (bool, error) { return s.inner.Release(ctx, name, owner) })
}

func (s *slowStore) Close(ctx context.Context) error {
	return s.inner.Close(ctx)
}

// call runs op between the two waits.
func (s *slowStore) call(ctx context.Context, op func() (bool, error)) (bool, error) {
	if err := pause(ctx, s.before); err != nil {
		return false, err
	}

	ok, err := op()

	if pauseErr := pause(ctx, s.after); pauseErr != nil {
		return false, pauseErr
	}

	return ok, err
}

// pause waits for d, or returns ctx's error once ctx ends first.
func pause(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// releaseIgnoringOwner is a store: a [lock.Local] whose release frees a name whoever holds it.
type releaseIgnoringOwner struct {
	local lock.Local

	mu      sync.Mutex
	holders map[string]string
}

func (*releaseIgnoringOwner) Open(context.Context) error {
	return nil
}

func (c *releaseIgnoringOwner) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	ok, err := c.local.Acquire(ctx, name, owner, ttl)

	if ok {
		if c.holders == nil {
			c.holders = map[string]string{}
		}

		c.holders[name] = owner
	}

	return ok, err
}

func (c *releaseIgnoringOwner) Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	return c.local.Refresh(ctx, name, owner, ttl)
}

// Release frees name as its latest holder, ignoring owner.
func (c *releaseIgnoringOwner) Release(ctx context.Context, name, _ string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.local.Release(ctx, name, c.holders[name])
}

func (c *releaseIgnoringOwner) Close(ctx context.Context) error {
	return c.local.Close(ctx)
}

// blockingStore is a store: a [lock.Local] whose calls block for an hour once their context has ended.
type blockingStore struct {
	local lock.Local
}

func (*blockingStore) Open(context.Context) error {
	return nil
}

func (s *blockingStore) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	stall(ctx)

	return s.local.Acquire(ctx, name, owner, ttl)
}

func (s *blockingStore) Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	stall(ctx)

	return s.local.Refresh(ctx, name, owner, ttl)
}

func (s *blockingStore) Release(ctx context.Context, name, owner string) (bool, error) {
	stall(ctx)

	return s.local.Release(ctx, name, owner)
}

func (s *blockingStore) Close(ctx context.Context) error {
	return s.local.Close(ctx)
}

// stall sleeps for an hour when ctx has ended.
func stall(ctx context.Context) {
	if ctx.Err() != nil {
		time.Sleep(time.Hour)
	}
}

// immortalStore is a store: a [lock.Local] that leases every name for an hour, whatever TTL it's given.
type immortalStore struct {
	local lock.Local
}

func (*immortalStore) Open(context.Context) error {
	return nil
}

func (s *immortalStore) Acquire(ctx context.Context, name, owner string, _ time.Duration) (bool, error) {
	return s.local.Acquire(ctx, name, owner, time.Hour)
}

func (s *immortalStore) Refresh(ctx context.Context, name, owner string, _ time.Duration) (bool, error) {
	return s.local.Refresh(ctx, name, owner, time.Hour)
}

func (s *immortalStore) Release(ctx context.Context, name, owner string) (bool, error) {
	return s.local.Release(ctx, name, owner)
}

func (s *immortalStore) Close(ctx context.Context) error {
	return s.local.Close(ctx)
}

// noExtendStore is a store: a [lock.Local] whose refresh confirms the owner holds the name but leaves the lease
// ending when its acquire set it to.
type noExtendStore struct {
	local lock.Local

	mu       sync.Mutex
	expiries map[string]time.Time
}

func (*noExtendStore) Open(context.Context) error {
	return nil
}

func (s *noExtendStore) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	expiry := time.Now().Add(ttl)

	ok, err := s.local.Acquire(ctx, name, owner, ttl)

	if ok {
		if s.expiries == nil {
			s.expiries = map[string]time.Time{}
		}

		s.expiries[name] = expiry
	}

	return ok, err
}

// Refresh refreshes name for the time its acquire left, so the lease ends no later than it did.
func (s *noExtendStore) Refresh(ctx context.Context, name, owner string, _ time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.local.Refresh(ctx, name, owner, time.Until(s.expiries[name]))
}

func (s *noExtendStore) Release(ctx context.Context, name, owner string) (bool, error) {
	return s.local.Release(ctx, name, owner)
}

func (s *noExtendStore) Close(ctx context.Context) error {
	return s.local.Close(ctx)
}

// shortLeaseStore is a store: a [lock.Local] whose refresh leases a name for a hundredth of the TTL it's given,
// so a refresh to a minute ends before a second; an acquire leases it for the full TTL.
type shortLeaseStore struct {
	local lock.Local
}

func (*shortLeaseStore) Open(context.Context) error {
	return nil
}

func (s *shortLeaseStore) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	return s.local.Acquire(ctx, name, owner, ttl)
}

func (s *shortLeaseStore) Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	return s.local.Refresh(ctx, name, owner, ttl/100)
}

func (s *shortLeaseStore) Release(ctx context.Context, name, owner string) (bool, error) {
	return s.local.Release(ctx, name, owner)
}

func (s *shortLeaseStore) Close(ctx context.Context) error {
	return s.local.Close(ctx)
}

// drainingStore is a blockingStore whose Close waits for every call in flight to return, as a connection pool's does.
type drainingStore struct {
	blocking blockingStore
	calls    sync.WaitGroup
}

func (*drainingStore) Open(context.Context) error {
	return nil
}

func (s *drainingStore) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	s.calls.Add(1)
	defer s.calls.Done()

	return s.blocking.Acquire(ctx, name, owner, ttl)
}

func (s *drainingStore) Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	s.calls.Add(1)
	defer s.calls.Done()

	return s.blocking.Refresh(ctx, name, owner, ttl)
}

func (s *drainingStore) Release(ctx context.Context, name, owner string) (bool, error) {
	s.calls.Add(1)
	defer s.calls.Done()

	return s.blocking.Release(ctx, name, owner)
}

// Close waits for every call in flight.
func (s *drainingStore) Close(ctx context.Context) error {
	s.calls.Wait()

	return s.blocking.Close(ctx)
}

// unreachableStore is a [lock.Local] that never answers when it opens: Open blocks for an hour, whatever its context.
type unreachableStore struct {
	lock.Local
}

func (*unreachableStore) Open(context.Context) error {
	time.Sleep(time.Hour)

	return errors.New("unreachable")
}

// panickingStore is a [lock.Local] that panics when it opens.
type panickingStore struct {
	lock.Local
}

func (*panickingStore) Open(context.Context) error {
	panic("unreachable store")
}

// noResetStore is a store: a noExtendStore whose re-acquire by the holder succeeds without resetting the TTL,
// and whose refresh does extend the lease.
type noResetStore struct {
	noExtendStore
}

func (*noResetStore) Open(context.Context) error {
	return nil
}

// Acquire reports a name its holder already holds as acquired, leaving its lease as it was.
func (s *noResetStore) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	if ok, err := s.noExtendStore.Refresh(ctx, name, owner, ttl); err != nil || ok {
		return ok, err
	}

	return s.noExtendStore.Acquire(ctx, name, owner, ttl)
}

func (s *noResetStore) Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	expiry := time.Now().Add(ttl)

	ok, err := s.local.Refresh(ctx, name, owner, ttl)

	if ok {
		s.expiries[name] = expiry
	}

	return ok, err
}

// goexitStore is a [lock.Local] that exits its goroutine when it opens, as a require on a captured *testing.T would.
type goexitStore struct {
	lock.Local
}

func (*goexitStore) Open(context.Context) error {
	runtime.Goexit()

	return errors.New("unreachable")
}

// openContextStore is a store: a [lock.Local] whose calls fail once the context its Open was given ends, as a
// client built on that context would.
type openContextStore struct {
	local lock.Local
	open  context.Context //nolint:containedctx // The broken store the suite must catch.
}

func (s *openContextStore) Open(ctx context.Context) error {
	s.open = ctx

	return nil
}

func (s *openContextStore) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	if err := s.open.Err(); err != nil {
		return false, err
	}

	return s.local.Acquire(ctx, name, owner, ttl)
}

func (s *openContextStore) Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	if err := s.open.Err(); err != nil {
		return false, err
	}

	return s.local.Refresh(ctx, name, owner, ttl)
}

func (s *openContextStore) Release(ctx context.Context, name, owner string) (bool, error) {
	if err := s.open.Err(); err != nil {
		return false, err
	}

	return s.local.Release(ctx, name, owner)
}

func (s *openContextStore) Close(ctx context.Context) error {
	return s.local.Close(ctx)
}
