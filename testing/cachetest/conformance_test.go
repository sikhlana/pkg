package cachetest_test

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/testing/cachetest"
)

// brokenEnv names the broken store TestConformanceFailsBrokenStore runs the suite against itself, in the subprocess
// each of its subtests starts.
const brokenEnv = "CACHETEST_BROKEN_STORE"

// lateBy is how long lateStore's first compare-and-swap and first increment take: past the suite's 5s bound on a call,
// so the suite abandons them and they return while the case is still running.
const lateBy = 5*time.Second + 200*time.Millisecond

// rerunTimeout bounds each re-run of the test binary, well under go test's own timeout.
const rerunTimeout = time.Minute

// var _ checks the test stores are the stores they stand for.
var (
	_ cache.ManyStore = (*manyStore)(nil)
	_ cache.Layered   = (*layeredStore)(nil)
)

func TestConformanceMemory(t *testing.T) {
	cachetest.Conformance(t, func(*testing.T) cache.Store { return cache.NewMemory(cache.MemoryConfig{}) })
}

func TestConformanceSharedStore(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("runs the suite twice; skipped under -short")
	}

	shared := cache.NewMemory(cache.MemoryConfig{})

	for _, run := range []string{"first", "second"} {
		t.Run(run, func(t *testing.T) {
			t.Parallel()

			cachetest.Conformance(t, func(*testing.T) cache.Store { return newPrefixStore(shared) })
		})
	}
}

func TestConformanceSlowStore(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the suite with 20ms added to every call; skipped under -short")
	}

	cachetest.Conformance(t, func(*testing.T) cache.Store {
		return &slowStore{Store: cache.NewMemory(cache.MemoryConfig{}), delay: 20 * time.Millisecond}
	})
}

func TestConformanceManyStore(t *testing.T) {
	cachetest.Conformance(t, func(*testing.T) cache.Store {
		return &manyStore{Memory: cache.NewMemory(cache.MemoryConfig{})}
	})
}

func TestConformanceLayered(t *testing.T) {
	cachetest.Conformance(t, func(*testing.T) cache.Store { return &layeredStore{} })
}

func TestConformanceFailsBrokenStore(t *testing.T) {
	t.Parallel()

	if kind := os.Getenv(brokenEnv); kind != "" {
		shared, same := cache.NewMemory(cache.MemoryConfig{}), cache.NewMemory(cache.MemoryConfig{})

		cachetest.Conformance(t, func(t *testing.T) cache.Store { return brokenStore(t, kind, shared, same) })

		return
	}

	if testing.Short() {
		t.Skip("re-runs the test binary; skipped under -short")
	}

	tests := []struct {
		name     string
		kind     string
		only     string
		fails    []string
		mentions string
		absent   string
	}{
		{
			name:     "compare-and-swap ignoring the old value",
			kind:     "cas",
			fails:    []string{"compare-and-swap_writes_only_when_the_value_matches"},
			mentions: "swapping a missing key from a value",
		},
		{
			name:     "flush removing every store's keys",
			kind:     "flushall",
			only:     "flush_removes_the_store's_keys_and_no_one_else's",
			fails:    []string{"flush_removes_the_store's_keys_and_no_one_else's"},
			mentions: "reading another store's key after this one was flushed",
		},
		{
			name:     "put deleting a stored value rather than replacing it",
			kind:     "putdeletes",
			only:     "a_stored_value_reads_back_with_its_remaining_lifetime",
			fails:    []string{"a_stored_value_reads_back_with_its_remaining_lifetime"},
			mentions: "read missing",
		},
		{
			name:     "values served until a sweep deletes them",
			kind:     "swept",
			only:     "a_value_expires_after_its_lifetime",
			fails:    []string{"a_value_expires_after_its_lifetime"},
			mentions: "after its write returned",
		},
		{
			name:     "a counter served until a sweep deletes it",
			kind:     "swept",
			only:     "increment_keeps_the_lifetime",
			fails:    []string{"increment_keeps_the_lifetime"},
			mentions: "after its write returned",
		},
		{
			name:     "values served with no lifetime left",
			kind:     "lapsed",
			only:     "a_value_expires_after_its_lifetime",
			fails:    []string{"a_value_expires_after_its_lifetime"},
			mentions: "the lifetime a value read back has left",
		},
		{
			name:     "a read failing as the value expires",
			kind:     "lapsefails",
			only:     "a_value_expires_after_its_lifetime",
			fails:    []string{"a_value_expires_after_its_lifetime"},
			mentions: "the key expired between two commands",
		},
		{
			name:     "increment reporting a stored counter missing",
			kind:     "incrmissing",
			only:     "increment_keeps_the_lifetime",
			fails:    []string{"increment_keeps_the_lifetime"},
			mentions: "read missing",
		},
		{
			name:     "increment returning its result through a float",
			kind:     "incrrounds",
			only:     "increment_reads_integers_and_refuses_a_non-integer_and_an_overflow",
			fails:    []string{"increment_reads_integers_and_refuses_a_non-integer_and_an_overflow"},
			mentions: `incrementing "9007199254740992" by 1`,
		},
		{
			name:     "open returning no store",
			kind:     "nilstore",
			only:     "a_missing_key_reads_as_missing",
			fails:    []string{"a_missing_key_reads_as_missing"},
			mentions: "cachetest: open returned no store",
			absent:   "nil pointer dereference",
		},
		{
			name:     "open returning the same store twice",
			kind:     "same",
			only:     "flush_removes_the_store's_keys_and_no_one_else's",
			fails:    []string{"flush_removes_the_store's_keys_and_no_one_else's"},
			mentions: "cachetest: open returned the same store twice",
		},
		{
			name:     "a closed store failing once opened again",
			kind:     "noreopen",
			only:     "a_closed_store_opens_again_and_works",
			fails:    []string{"a_closed_store_opens_again_and_works"},
			mentions: "store closed for good",
		},
		{
			// Under -race, as make test runs, a result the suite read before abandoning a late call and the late call's
			// own write to it would be reported as a data race.
			name:     "calls returning after the suite gave up on them",
			kind:     "late",
			only:     "(racing_swaps_give_one_winner|increment_is_atomic)",
			fails:    []string{"racing_swaps_give_one_winner", "increment_is_atomic"},
			mentions: "didn't return within",
			absent:   "DATA RACE",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			out := rerunBroken(t, tt.kind, tt.only)

			for _, fails := range tt.fails {
				assert.Contains(t, out, "--- FAIL: TestConformanceFailsBrokenStore/"+fails)
			}

			assert.Contains(t, out, tt.mentions)

			if tt.absent != "" {
				assert.NotContains(t, out, tt.absent, "the re-run's output")
			}
		})
	}
}

// rerunBroken re-runs TestConformanceFailsBrokenStore against the broken store kind names, only the subtests only
// matches when it's set, and returns its output, failing t unless the run fails within rerunTimeout.
func rerunBroken(t *testing.T, kind, only string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), rerunTimeout)
	defer cancel()

	run := "^TestConformanceFailsBrokenStore$"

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

// brokenStore returns the broken store kind names, over shared when it shares a store across calls, or same itself
// when it returns one store from every call, failing t for an unknown kind.
func brokenStore(t *testing.T, kind string, shared, same *cache.Memory) cache.Store {
	t.Helper()

	switch kind {
	case "cas":
		return &casIgnoringOld{Memory: cache.NewMemory(cache.MemoryConfig{})}
	case "flushall":
		return &flushAllStore{prefixStore: newPrefixStore(shared)}
	case "putdeletes":
		return &putDeletingStore{Memory: cache.NewMemory(cache.MemoryConfig{})}
	case "swept":
		return &sweptStore{Memory: cache.NewMemory(cache.MemoryConfig{}), overstay: 3 * time.Second}
	case "lapsed":
		return &sweptStore{
			Memory:   cache.NewMemory(cache.MemoryConfig{}),
			overstay: 500 * time.Millisecond,
			honest:   true,
		}
	case "lapsefails":
		return &lapseFailingStore{Memory: cache.NewMemory(cache.MemoryConfig{})}
	case "incrmissing":
		return &incrementMissingStore{Memory: cache.NewMemory(cache.MemoryConfig{})}
	case "incrrounds":
		return &incrementRoundingStore{Memory: cache.NewMemory(cache.MemoryConfig{})}
	case "nilstore":
		return nil
	case "same":
		return same
	case "noreopen":
		return &closedForGoodStore{Memory: cache.NewMemory(cache.MemoryConfig{})}
	case "late":
		return &lateStore{Memory: cache.NewMemory(cache.MemoryConfig{})}
	default:
		require.FailNow(t, "unknown broken store", "%s=%q", brokenEnv, kind)

		return nil
	}
}

// slowStore is a store over Store, whose calls wait delay before reaching it, returning early with the
// context's error once it ends.
type slowStore struct {
	cache.Store

	delay time.Duration
}

func (s *slowStore) Get(ctx context.Context, key string) ([]byte, time.Duration, error) {
	if err := s.pause(ctx); err != nil {
		return nil, 0, err
	}

	return s.Store.Get(ctx, key)
}

func (s *slowStore) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if err := s.pause(ctx); err != nil {
		return err
	}

	return s.Store.Put(ctx, key, value, ttl)
}

func (s *slowStore) CompareAndSwap(
	ctx context.Context,
	key string,
	old, value []byte,
	ttl time.Duration,
) (bool, error) {
	if err := s.pause(ctx); err != nil {
		return false, err
	}

	return s.Store.CompareAndSwap(ctx, key, old, value, ttl)
}

func (s *slowStore) Increment(ctx context.Context, key string, by int64) (int64, bool, error) {
	if err := s.pause(ctx); err != nil {
		return 0, false, err
	}

	return s.Store.Increment(ctx, key, by)
}

func (s *slowStore) Forget(ctx context.Context, key string) error {
	if err := s.pause(ctx); err != nil {
		return err
	}

	return s.Store.Forget(ctx, key)
}

func (s *slowStore) Flush(ctx context.Context) error {
	if err := s.pause(ctx); err != nil {
		return err
	}

	return s.Store.Flush(ctx)
}

// pause waits for s.delay, or returns ctx's error once ctx ends first.
func (s *slowStore) pause(ctx context.Context) error {
	t := time.NewTimer(s.delay)
	defer t.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// manyStore is a store: a [cache.Memory] that batches by making one call per key.
type manyStore struct {
	*cache.Memory
}

func (s *manyStore) GetMany(ctx context.Context, keys []string) ([]cache.Entry, error) {
	entries := make([]cache.Entry, 0, len(keys))

	for _, key := range keys {
		value, ttl, err := s.Get(ctx, key)
		if err != nil {
			return nil, err
		}

		entries = append(entries, cache.Entry{Value: value, TTL: ttl})
	}

	return entries, nil
}

func (s *manyStore) PutMany(ctx context.Context, values map[string][]byte, ttl time.Duration) error {
	for key, value := range values {
		if err := s.Put(ctx, key, value, ttl); err != nil {
			return err
		}
	}

	return nil
}

// errOpenedLayered is what layeredStore's Open fails with: cache never opens a layered store that way.
var errOpenedLayered = errors.New("a layered store opened with Open")

// layeredStore is a [cache.Layered] store that passes every call to the store beneath, which it doesn't own, so its
// Close leaves that store open.
type layeredStore struct {
	cache.Store
}

func (*layeredStore) Open(context.Context) error {
	return errOpenedLayered
}

func (*layeredStore) Under() string {
	return "memory"
}

func (s *layeredStore) OpenOver(_ context.Context, under cache.Store) error {
	if under == nil {
		return errors.New("no store beneath")
	}

	s.Store = under

	return nil
}

func (*layeredStore) Close(context.Context) error {
	return nil
}

// casIgnoringOld is a store: a [cache.Memory] whose compare-and-swap writes whatever the key holds.
type casIgnoringOld struct {
	*cache.Memory
}

// CompareAndSwap writes value, or deletes the key for a nil value, ignoring old.
func (s *casIgnoringOld) CompareAndSwap(
	ctx context.Context,
	key string,
	_, value []byte,
	ttl time.Duration,
) (bool, error) {
	if value == nil {
		return true, s.Forget(ctx, key)
	}

	return true, s.Put(ctx, key, value, ttl)
}

// prefixStore is a store: a namespace of its own over a store it shares, keeping its keys under a random
// prefix and tracking the keys it wrote, so its Flush removes only those.
type prefixStore struct {
	shared *cache.Memory
	prefix string

	mu   sync.Mutex
	keys map[string]struct{}
}

// newPrefixStore returns a [prefixStore] with a fresh prefix over shared.
func newPrefixStore(shared *cache.Memory) *prefixStore {
	return &prefixStore{shared: shared, prefix: rand.Text() + ":", keys: map[string]struct{}{}}
}

// Open does nothing: the shared store is open already.
func (*prefixStore) Open(context.Context) error {
	return nil
}

func (s *prefixStore) Get(ctx context.Context, key string) ([]byte, time.Duration, error) {
	return s.shared.Get(ctx, s.prefix+key)
}

func (s *prefixStore) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	s.track(key)

	return s.shared.Put(ctx, s.prefix+key, value, ttl)
}

func (s *prefixStore) CompareAndSwap(
	ctx context.Context,
	key string,
	old, value []byte,
	ttl time.Duration,
) (bool, error) {
	s.track(key)

	return s.shared.CompareAndSwap(ctx, s.prefix+key, old, value, ttl)
}

func (s *prefixStore) Increment(ctx context.Context, key string, by int64) (int64, bool, error) {
	return s.shared.Increment(ctx, s.prefix+key, by)
}

func (s *prefixStore) Forget(ctx context.Context, key string) error {
	return s.shared.Forget(ctx, s.prefix+key)
}

// Flush forgets every key s wrote.
func (s *prefixStore) Flush(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for key := range s.keys {
		if err := s.shared.Forget(ctx, s.prefix+key); err != nil {
			return err
		}
	}

	clear(s.keys)

	return nil
}

// Close leaves the shared store open: s doesn't own it.
func (*prefixStore) Close(context.Context) error {
	return nil
}

// track records key as one s wrote.
func (s *prefixStore) track(key string) {
	s.mu.Lock()
	s.keys[key] = struct{}{}
	s.mu.Unlock()
}

// flushAllStore is a store: a [prefixStore] whose Flush removes every key in the shared store, as FLUSHDB
// would.
type flushAllStore struct {
	*prefixStore
}

func (s *flushAllStore) Flush(ctx context.Context) error {
	return s.shared.Flush(ctx)
}

// putDeletingStore is a store: a [cache.Memory] whose Put of a key holding a value deletes it rather than
// replacing it.
type putDeletingStore struct {
	*cache.Memory
}

func (s *putDeletingStore) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if cur, _, err := s.Get(ctx, key); err != nil || cur != nil {
		return errors.Join(err, s.Forget(ctx, key))
	}

	return s.Memory.Put(ctx, key, value, ttl)
}

// sweptStore is a store: a [cache.Memory] that serves each value for overstay after its lifetime has passed, as a store
// does that checks no expiry on a read and deletes expired rows now and then. It reports a lifetime of a millisecond for
// one it should have dropped or, when honest is set, the zero or negative lifetime left.
type sweptStore struct {
	*cache.Memory

	overstay time.Duration
	honest   bool
}

func (s *sweptStore) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	return s.Memory.Put(ctx, key, value, ttl+s.overstay)
}

func (s *sweptStore) Get(ctx context.Context, key string) ([]byte, time.Duration, error) {
	value, ttl, err := s.Memory.Get(ctx, key)

	if err != nil || value == nil {
		return nil, 0, err
	}

	ttl -= s.overstay

	if !s.honest {
		ttl = max(ttl, time.Millisecond)
	}

	return value, ttl, nil
}

// errLapsed is what lapseFailingStore's Get fails with the first time it finds a value gone.
var errLapsed = errors.New("the key expired between two commands")

// lapseFailingStore is a store: a [cache.Memory] whose Get fails once as a value it has read expires, as one reading the
// value and its lifetime in two commands can.
type lapseFailingStore struct {
	*cache.Memory

	found  atomic.Bool
	failed atomic.Bool
}

func (s *lapseFailingStore) Get(ctx context.Context, key string) ([]byte, time.Duration, error) {
	value, ttl, err := s.Memory.Get(ctx, key)

	switch {
	case err != nil:
		return nil, 0, err
	case value != nil:
		s.found.Store(true)
	case s.found.Load() && !s.failed.Swap(true):
		return nil, 0, errLapsed
	}

	return value, ttl, nil
}

// incrementMissingStore is a store: a [cache.Memory] whose Increment reports every key missing.
type incrementMissingStore struct {
	*cache.Memory
}

func (*incrementMissingStore) Increment(context.Context, string, int64) (int64, bool, error) {
	return 0, false, nil
}

// incrementRoundingStore is a store: a [cache.Memory] whose Increment stores the right number and returns it rounded
// to a float64, as a Redis script returning INCRBY's reply does.
type incrementRoundingStore struct {
	*cache.Memory
}

func (s *incrementRoundingStore) Increment(ctx context.Context, key string, by int64) (int64, bool, error) {
	n, found, err := s.Memory.Increment(ctx, key, by)

	return int64(float64(n)), found, err
}

// errClosedForGood is what closedForGoodStore's Put fails with once it has been closed.
var errClosedForGood = errors.New("store closed for good")

// closedForGoodStore is a store: a [cache.Memory] whose Put fails once it has been closed, opened again or not.
type closedForGoodStore struct {
	*cache.Memory

	closed atomic.Bool
}

func (s *closedForGoodStore) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if s.closed.Load() {
		return errClosedForGood
	}

	return s.Memory.Put(ctx, key, value, ttl)
}

func (s *closedForGoodStore) Close(ctx context.Context) error {
	s.closed.Store(true)

	return s.Memory.Close(ctx)
}

// lateStore is a store: a [cache.Memory] whose first compare-and-swap and first increment take lateBy before
// they act and return, and whose Close waits for calls in flight, so the late ones return before the test binary
// exits.
type lateStore struct {
	*cache.Memory

	swapped     atomic.Bool
	incremented atomic.Bool
	calls       sync.WaitGroup
}

func (s *lateStore) CompareAndSwap(
	ctx context.Context,
	key string,
	old, value []byte,
	ttl time.Duration,
) (bool, error) {
	s.calls.Add(1)
	defer s.calls.Done()

	if !s.swapped.Swap(true) {
		time.Sleep(lateBy)
	}

	return s.Memory.CompareAndSwap(context.WithoutCancel(ctx), key, old, value, ttl)
}

func (s *lateStore) Increment(ctx context.Context, key string, by int64) (int64, bool, error) {
	s.calls.Add(1)
	defer s.calls.Done()

	if !s.incremented.Swap(true) {
		time.Sleep(lateBy)
	}

	return s.Memory.Increment(context.WithoutCancel(ctx), key, by)
}

// Close waits for every call in flight.
func (s *lateStore) Close(ctx context.Context) error {
	s.calls.Wait()

	return s.Memory.Close(ctx)
}
