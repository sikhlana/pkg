package cachetest

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"reflect"
	"runtime/debug"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cache"
)

// The timings the suite's cases use: a short lifetime for the values a case waits out, a long one for values that
// must outlast the case, how far under the long one a lifetime read back may be, how long past its lifetime a value may
// still read back, for a store's clock that steps, how often a case polls meanwhile, and how soon a call with a
// cancelled context must return.
const (
	shortTTL      = 300 * time.Millisecond
	longTTL       = time.Minute
	lifetimeSlack = 10 * time.Second
	expirySlack   = 500 * time.Millisecond
	expiryPoll    = 20 * time.Millisecond
	promptReturn  = time.Second
)

// callWait bounds opening and closing the store and every store call a case makes, so a store that never answers
// fails the case, naming the step, rather than hanging the test binary.
const callWait = 5 * time.Second

// racers is how many callers race on one key in the racing cases, and increments how many times each adds one in the
// atomic increment case.
const (
	racers     = 16
	increments = 10
)

// conformanceCase is one case of the contract, run as a subtest under its name on the store the subtest opened.
type conformanceCase struct {
	name string
	run  func(t *testing.T, o *openedStore)
}

// onStore adapts a case that only uses the opened store.
func onStore(run func(t *testing.T, s cache.Store)) func(t *testing.T, o *openedStore) {
	return func(t *testing.T, o *openedStore) { run(t, o.store) }
}

// cases returns the contract [Conformance] checks, in the order it runs it. openAnother opens a second store, other
// than first, for the flush case.
func cases(openAnother func(t *testing.T, first cache.Store) cache.Store) []conformanceCase {
	return []conformanceCase{
		{"a stored value reads back with its remaining lifetime", onStore(storedValueReadsBack)},
		{"a missing key reads as missing", onStore(missingKeyReadsMissing)},
		{"a value expires after its lifetime", onStore(valueExpires)},
		{"forget removes one key", onStore(forgetRemovesOneKey)},
		{"batched reads and writes match single ones", onStore(batchedMatchSingle)},
		{"keys are independent", onStore(keysAreIndependent)},
		{"compare-and-swap writes only when the value matches", onStore(compareAndSwapMatches)},
		{"compare-and-swap to no value deletes", onStore(compareAndSwapDeletes)},
		{"racing swaps give one winner", onStore(racingSwapsGiveOneWinner)},
		{"increment is atomic", onStore(incrementIsAtomic)},
		{"increment takes negative amounts", onStore(incrementTakesNegative)},
		{"increment keeps the lifetime", onStore(incrementKeepsLifetime)},
		{"increment doesn't create a missing key", onStore(incrementDoesNotCreate)},
		{"increment reads integers and refuses a non-integer and an overflow", onStore(incrementReadsIntegers)},
		{"a cancelled context returns promptly", onStore(cancelledContextReturnsPromptly)},
		{"flush removes the store's keys and no one else's", onStore(func(t *testing.T, s cache.Store) {
			flushRemovesKeys(t, s, openAnother(t, s))
		})},
		{"a closed store opens again and works", closedStoreReopens},
	}
}

// Conformance runs cache's [cache.Store] contract against the store open returns, as subtests of t, one per case,
// so a failure names the case it broke:
//
//   - a stored value reads back with the lifetime it has left, and a put replaces the value and its lifetime;
//   - a missing key reads as missing;
//   - a value expires once its lifetime has passed, and never reads back with no lifetime left;
//   - forget removes one key, and forgetting a missing key succeeds;
//   - batched reads and writes match single ones, when the store is a [cache.ManyStore], and the case is skipped
//     otherwise;
//   - keys are independent;
//   - compare-and-swap writes only when the key holds the old value, a nil old matching only a missing key;
//   - compare-and-swap to a nil value deletes the key;
//   - callers racing to swap one key give exactly one winner;
//   - concurrent increments each see a value of their own and add up;
//   - increment takes negative amounts;
//   - increment keeps the key's lifetime;
//   - increment of a missing key reports it missing and creates nothing;
//   - increment reads "0", "-5" and 2^53, returning the exact result past the integers a float64 holds, and fails with
//     [cache.ErrNotInteger] for a value that isn't a decimal integer ("abc", "1.5"), and with [cache.ErrOverflow] for a
//     result that wouldn't fit an int64, changing nothing;
//   - a call with a cancelled context returns within a second;
//   - flush removes the store's keys and leaves those of a second store opened with open, and a flush with a
//     cancelled context returns within a second;
//   - a store opened, closed and opened again reads back a value put after reopening, as when an app starts again.
//
// Each subtest calls open with its own [testing.T] and opens the store, closing it when the subtest ends; open must
// return a store, not nil. A [cache.Layered] store is opened with [cache.Layered.OpenOver] over a fresh [cache.Memory],
// opened first, as cache opens it over the store beneath, and that store is closed after the layer. [cache.Store.Open] and OpenOver get a context that
// ends as soon as they return, as an app's start context does, so a store must not keep it for its calls. Opening and
// [cache.Store.Close] must each return within 5s, without error or panic, or the case fails naming the step; so must
// every other store call. Close may run while a call the cancelled-context case left behind is still in flight, so a
// Close that waits for calls in flight must not wait on one blocked by its ended context.
//
// Each call of open must return a store whose Flush removes only the keys written through it: over a
// backend shared across calls or with other tests, give each call a namespace of its own, such as a fresh key prefix.
// The flush case opens a second store with open, puts a key in each, flushes the first and checks the second's key
// survives; open returning the same store twice fails the case, saying so. For a layered store it doesn't check what a
// flush does to the store beneath, since each opened layer sits on a fresh memory store of its own. Keys are random and fresh in every subtest, so the suite can otherwise run against a backend shared with
// other tests, or in parallel with itself. Cases that wait for a value to expire use lifetimes of 300ms and poll for
// the expiry. Expiry must follow the store's own clock: a value must read back until its lifetime, timed from before
// the write was sent, has passed, and a read sent over 500ms after its lifetime, timed from when the write returned,
// must find it missing, so a store adding latency passes. A read that fails as the value expires fails the case.
// Subtests run one after another and finish before Conformance returns.
func Conformance(t *testing.T, open func(t *testing.T) cache.Store) {
	t.Helper()

	openAnother := func(t *testing.T, first cache.Store) cache.Store {
		t.Helper()

		s := build(t, open)

		if reflect.TypeOf(s) == reflect.TypeOf(first) && reflect.TypeOf(s).Comparable() && s == first {
			require.FailNow(t, "cachetest: open returned the same store twice",
				"each call of open must return a store of its own, for the flush case to open a second one")
		}

		return openStore(t, s).store
	}

	for _, c := range cases(openAnother) {
		t.Run(c.name, func(t *testing.T) {
			c.run(t, openStore(t, build(t, open)))
		})
	}
}

// build returns the store open returns, failing t when it's nil.
func build(t *testing.T, open func(t *testing.T) cache.Store) cache.Store {
	t.Helper()

	s := open(t)
	require.NotNil(t, s, "cachetest: open returned no store")

	return s
}

// openedStore is a store a subtest opened, the fresh [cache.Memory] beneath it when it's [cache.Layered], and whether
// they're open now, so the subtest's cleanup closes them only then.
type openedStore struct {
	store  cache.Store
	under  cache.Store
	isOpen bool
}

// openStore opens s, over a fresh [cache.Memory] when it's [cache.Layered], and closes it, then the store beneath it,
// while they're open, when t ends.
func openStore(t *testing.T, s cache.Store) *openedStore {
	t.Helper()

	o := &openedStore{store: s}

	if _, isLayered := s.(cache.Layered); isLayered {
		o.under = cache.NewMemory(cache.MemoryConfig{})
	}

	o.open(t, "opening")

	t.Cleanup(func() {
		if o.isOpen {
			o.close(t)
		}
	})

	return o
}

// open opens the store beneath o's store, if any, then o's store, over it when it's [cache.Layered], each on a context
// that ends when opening returns, failing t, naming step, when either errors, panics or doesn't return within
// callWait.
func (o *openedStore) open(t *testing.T, step string) {
	t.Helper()

	// The open context ends when opening returns, as fx's start context does once the app has started.
	openCtx, cancel := context.WithCancel(t.Context())
	defer cancel()

	if o.under != nil {
		_, err := call(step, func() (struct{}, error) { return struct{}{}, o.under.Open(openCtx) })
		require.NoError(t, err, "cachetest: %s the store beneath", step)
	}

	_, err := call(step, func() (struct{}, error) {
		if layered, isLayered := o.store.(cache.Layered); isLayered {
			return struct{}{}, layered.OpenOver(openCtx, o.under)
		}

		return struct{}{}, o.store.Open(openCtx)
	})

	cancel()

	if err != nil && o.under != nil {
		closeStore(t, o.under, "the store beneath")
	}

	require.NoError(t, err, "cachetest: %s the store", step)

	o.isOpen = true
}

// close closes o's store, then the store beneath it, if any.
func (o *openedStore) close(t *testing.T) {
	t.Helper()

	o.isOpen = false

	closeStore(t, o.store, "the store")

	if o.under != nil {
		closeStore(t, o.under, "the store beneath")
	}
}

// closeStore closes s, failing t, naming what s is, when Close errors, panics or doesn't return within callWait.
func closeStore(t *testing.T, s cache.Store, what string) {
	t.Helper()

	_, err := call("Close", func() (struct{}, error) {
		return struct{}{}, s.Close(context.WithoutCancel(t.Context()))
	})
	assert.NoError(t, err, "cachetest: closing %s", what)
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

// storedValueReadsBack checks a stored value reads back with the lifetime it has left, and a second put replaces the
// value and its lifetime.
func storedValueReadsBack(t *testing.T, s cache.Store) {
	key := newKey()

	put(t, s, key, []byte("first"), longTTL)

	value, ttl := get(t, s, key)
	assert.Equal(t, "first", string(value), "reading a stored value")
	assertLifetime(t, ttl, "the lifetime a stored value has left")

	sent := time.Now()

	put(t, s, key, []byte("second"), shortTTL)

	value, ttl = get(t, s, key)

	if requireLive(t, sent, value != nil, "a replaced value") {
		assert.Equal(t, "second", string(value), "reading a replaced value")
		assert.LessOrEqual(t, ttl, shortTTL, "the lifetime a replaced value has left, replaced with a %s one",
			shortTTL)
	}
}

// missingKeyReadsMissing checks a key never written reads as nil, 0 and a nil error.
func missingKeyReadsMissing(t *testing.T, s cache.Store) {
	value, ttl := get(t, s, newKey())
	assert.Nil(t, value, "reading a missing key")
	assert.Zero(t, ttl, "the lifetime of a missing key")
}

// valueExpires checks a value stored for shortTTL reports no more than that left, and then expires.
func valueExpires(t *testing.T, s cache.Store) {
	key := newKey()

	sent := time.Now()

	put(t, s, key, []byte("short"), shortTTL)

	written := time.Now()

	if value, ttl := get(t, s, key); requireLive(t, sent, value != nil, "a value") {
		assert.LessOrEqual(t, ttl, shortTTL, "the lifetime a value stored for %s has left", shortTTL)
	}

	awaitExpiry(t, s, key, written)
}

// forgetRemovesOneKey checks forget removes the key it's given and no other, and succeeds for a missing key.
func forgetRemovesOneKey(t *testing.T, s cache.Store) {
	key, other := newKey(), newKey()

	put(t, s, key, []byte("gone"), longTTL)
	put(t, s, other, []byte("kept"), longTTL)
	forget(t, s, key)

	value, _ := get(t, s, key)
	assert.Nil(t, value, "reading a forgotten key")

	value, _ = get(t, s, other)
	assert.Equal(t, "kept", string(value), "reading another key after one was forgotten")

	forget(t, s, newKey())
}

// batchedMatchSingle checks a [cache.ManyStore]'s batched reads and writes agree with single ones: values put together
// read back one by one, and values put one by one read back together, in order, with a nil value for a missing key.
func batchedMatchSingle(t *testing.T, s cache.Store) {
	many, ok := s.(cache.ManyStore)

	if !ok {
		t.Skip("the store isn't a cache.ManyStore")
	}

	first, second := newKey(), newKey()

	_, err := call("PutMany", func() (struct{}, error) {
		return struct{}{}, many.PutMany(t.Context(), map[string][]byte{first: []byte("one"), second: []byte("two")},
			longTTL)
	})
	require.NoError(t, err, "putting several values")

	for key, want := range map[string]string{first: "one", second: "two"} {
		value, ttl := get(t, s, key)
		assert.Equal(t, want, string(value), "reading a value put with others")
		assertLifetime(t, ttl, "the lifetime a value put with others has left")
	}

	third := newKey()

	put(t, s, third, []byte("three"), longTTL)

	entries, err := call("GetMany", func() ([]cache.Entry, error) {
		return many.GetMany(t.Context(), []string{first, newKey(), third})
	})
	require.NoError(t, err, "reading several values")
	require.Len(t, entries, 3, "the entries read for three keys")
	assert.Equal(t, "one", string(entries[0].Value), "the first of several values read")
	assertLifetime(t, entries[0].TTL, "the lifetime of the first of several values read")
	assert.Nil(t, entries[1].Value, "a missing key among several read")
	assert.Zero(t, entries[1].TTL, "the lifetime of a missing key among several read")
	assert.Equal(t, "three", string(entries[2].Value), "the third of several values read, put on its own")
	assertLifetime(t, entries[2].TTL, "the lifetime of the third of several values read")
}

// keysAreIndependent checks writing, swapping, incrementing and forgetting one key leaves another as it was.
func keysAreIndependent(t *testing.T, s cache.Store) {
	text, counter := newKey(), newKey()

	put(t, s, text, []byte("text"), longTTL)
	put(t, s, counter, []byte("1"), longTTL)

	n, found := incr(t, s, counter, 1)
	require.True(t, found, "incrementing a stored counter")
	assert.Equal(t, int64(2), n, "incrementing a stored counter")

	value, _ := get(t, s, text)
	assert.Equal(t, "text", string(value), "reading a key after another was incremented")

	assert.True(t, swap(t, s, text, []byte("text"), []byte("swapped")), "swapping a stored value")

	value, _ = get(t, s, counter)
	assert.Equal(t, "2", string(value), "reading a key after another was swapped")

	forget(t, s, text)

	value, _ = get(t, s, counter)
	assert.Equal(t, "2", string(value), "reading a key after another was forgotten")
}

// compareAndSwapMatches checks compare-and-swap writes only when the key holds the old value, a nil old matching only
// a missing key, and leaves the key as it was when it doesn't.
func compareAndSwapMatches(t *testing.T, s cache.Store) {
	key := newKey()

	assert.False(t, swap(t, s, key, []byte("other"), []byte("new")), "swapping a missing key from a value")

	value, _ := get(t, s, key)
	assert.Nil(t, value, "reading a missing key after a swap from a value")

	assert.True(t, swap(t, s, key, nil, []byte("first")), "swapping a missing key from no value")

	value, ttl := get(t, s, key)
	assert.Equal(t, "first", string(value), "reading a value swapped in from no value")
	assertLifetime(t, ttl, "the lifetime of a value swapped in")

	assert.False(t, swap(t, s, key, nil, []byte("second")), "swapping a stored key from no value")
	assert.False(t, swap(t, s, key, []byte("other"), []byte("second")),
		"swapping a stored key from a value it doesn't hold")

	value, _ = get(t, s, key)
	assert.Equal(t, "first", string(value), "reading a value after swaps from values it doesn't hold")

	assert.True(t, swap(t, s, key, []byte("first"), []byte("second")),
		"swapping a stored key from the value it holds")

	value, _ = get(t, s, key)
	assert.Equal(t, "second", string(value), "reading a value swapped from the one it held")
}

// compareAndSwapDeletes checks compare-and-swap to a nil value deletes the key when it holds the old value, and
// leaves it when it doesn't.
func compareAndSwapDeletes(t *testing.T, s cache.Store) {
	key := newKey()

	put(t, s, key, []byte("value"), longTTL)

	assert.False(t, swap(t, s, key, []byte("other"), nil), "deleting a key from a value it doesn't hold")

	value, _ := get(t, s, key)
	assert.Equal(t, "value", string(value), "reading a key after a delete from a value it doesn't hold")

	assert.True(t, swap(t, s, key, []byte("value"), nil), "deleting a key from the value it holds")

	value, ttl := get(t, s, key)
	assert.Nil(t, value, "reading a key deleted by a swap")
	assert.Zero(t, ttl, "the lifetime of a key deleted by a swap")
}

// racingSwapsGiveOneWinner checks callers swapping one missing key from no value at once give exactly one winner,
// whose value the key then holds, and so do callers swapping it from that value.
func racingSwapsGiveOneWinner(t *testing.T, s cache.Store) {
	key := newKey()

	winner := race(t, s, key, nil)
	value, _ := get(t, s, key)
	assert.Equal(t, string(winner), string(value), "reading a key after racing swaps from no value")

	next := race(t, s, key, winner)
	value, _ = get(t, s, key)
	assert.Equal(t, string(next), string(value), "reading a key after racing swaps from a value")
}

// race has racers callers swap key from old to a value of their own at once, checks exactly one wins and none fails,
// and returns the winner's value.
func race(t *testing.T, s cache.Store, key string, old []byte) []byte {
	t.Helper()

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		winners [][]byte
		errs    []error
	)

	for range racers {
		wg.Go(func() {
			value := []byte(rand.Text())

			ok, err := call("CompareAndSwap", func() (bool, error) {
				return s.CompareAndSwap(t.Context(), key, old, value, longTTL)
			})

			mu.Lock()
			defer mu.Unlock()

			if err != nil {
				errs = append(errs, err)
			}

			if ok {
				winners = append(winners, value)
			}
		})
	}

	wg.Wait()

	require.Empty(t, errs, "racing swaps of one key")
	require.Len(t, winners, 1, "winners among %d callers racing to swap one key", racers)

	return winners[0]
}

// incrementIsAtomic checks racers callers each incrementing one counter increments times at once see a result of
// their own every time, and leave the counter at the sum.
func incrementIsAtomic(t *testing.T, s cache.Store) {
	key := newKey()

	put(t, s, key, []byte("0"), longTTL)

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		results = map[int64]int{}
		errs    []error
	)

	for range racers {
		wg.Go(func() {
			for range increments {
				r, err := call("Increment", func() (counted, error) {
					n, found, err := s.Increment(t.Context(), key, 1)

					return counted{n: n, found: found}, err
				})

				mu.Lock()

				switch {
				case err != nil:
					errs = append(errs, err)
				case !r.found:
					errs = append(errs, errors.New("a stored counter reported missing"))
				default:
					results[r.n]++
				}

				mu.Unlock()
			}
		})
	}

	wg.Wait()

	require.Empty(t, errs, "concurrent increments of one counter")
	assert.Len(t, results, racers*increments, "distinct results of %d concurrent increments", racers*increments)

	value, _ := get(t, s, key)
	assert.Equal(t, strconv.Itoa(racers*increments), string(value), "a counter after %d concurrent increments",
		racers*increments)
}

// incrementTakesNegative checks a negative increment subtracts, below zero too.
func incrementTakesNegative(t *testing.T, s cache.Store) {
	key := newKey()

	put(t, s, key, []byte("5"), longTTL)

	n, found := incr(t, s, key, -7)
	require.True(t, found, "decrementing a stored counter")
	assert.Equal(t, int64(-2), n, "decrementing 5 by 7")

	value, _ := get(t, s, key)
	assert.Equal(t, "-2", string(value), "reading a decremented counter")
}

// incrementKeepsLifetime checks an increment leaves the counter's lifetime as it was: no longer than it had, and still
// expiring.
func incrementKeepsLifetime(t *testing.T, s cache.Store) {
	key := newKey()

	sent := time.Now()

	put(t, s, key, []byte("1"), shortTTL)

	written := time.Now()

	if _, found := incr(t, s, key, 1); !requireLive(t, sent, found, "a counter being incremented") {
		return
	}

	if value, ttl := get(t, s, key); requireLive(t, sent, value != nil, "an incremented counter") {
		assert.LessOrEqual(t, ttl, shortTTL, "the lifetime an incremented counter stored for %s has left", shortTTL)
	}

	awaitExpiry(t, s, key, written)
}

// incrementDoesNotCreate checks an increment of a missing key reports it missing and stores nothing.
func incrementDoesNotCreate(t *testing.T, s cache.Store) {
	key := newKey()

	_, found := incr(t, s, key, 1)
	assert.False(t, found, "incrementing a missing key")

	value, _ := get(t, s, key)
	assert.Nil(t, value, "reading a missing key after incrementing it")
}

// incrementReadsIntegers checks an increment reads the decimal integers "0", "-5" and 2^53, whose successor a store
// that passes its result through a float64 rounds, and fails with [cache.ErrNotInteger] for a value that isn't one, and
// with [cache.ErrOverflow] for a result that wouldn't fit an int64, both leaving the value as it was. Which forms
// beyond those a store refuses ("+5", "007") is the store's own tests' to check, against [cache.Store]'s canonical
// form.
func incrementReadsIntegers(t *testing.T, s cache.Store) {
	for value, want := range map[string]int64{"0": 1, "-5": -4, "9007199254740992": 9007199254740993} {
		key := newKey()

		put(t, s, key, []byte(value), longTTL)

		n, found := incr(t, s, key, 1)
		require.True(t, found, "incrementing %q", value)
		assert.Equal(t, want, n, "incrementing %q by 1", value)
	}

	refusals := []struct {
		value string
		by    int64
		err   error
	}{
		{"abc", 1, cache.ErrNotInteger},
		{"1.5", 1, cache.ErrNotInteger},
		{strconv.FormatInt(math.MaxInt64, 10), 1, cache.ErrOverflow},
		{strconv.FormatInt(math.MinInt64, 10), -1, cache.ErrOverflow},
	}

	for _, r := range refusals {
		key := newKey()

		put(t, s, key, []byte(r.value), longTTL)

		_, err := call("Increment", func() (counted, error) {
			_, _, err := s.Increment(t.Context(), key, r.by)

			return counted{}, err
		})
		require.ErrorIs(t, err, r.err, "incrementing %q by %d", r.value, r.by)

		value, _ := get(t, s, key)
		assert.Equal(t, r.value, string(value), "reading %q after incrementing it failed", r.value)
	}
}

// cancelledContextReturnsPromptly checks each operation but Flush, which [flushRemovesKeys] checks, given a cancelled
// context returns within promptReturn, whatever it reports, failing the case, naming the operation, for one that
// doesn't.
func cancelledContextReturnsPromptly(t *testing.T, s cache.Store) {
	key := newKey()

	put(t, s, key, []byte("1"), longTTL)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	ops := []operation{
		{"Get", func() { _, _, _ = s.Get(ctx, key) }},
		{"Put", func() { _ = s.Put(ctx, newKey(), []byte("1"), longTTL) }},
		{"CompareAndSwap", func() { _, _ = s.CompareAndSwap(ctx, key, []byte("1"), []byte("2"), longTTL) }},
		{"Increment", func() { _, _, _ = s.Increment(ctx, key, 1) }},
		{"Forget", func() { _ = s.Forget(ctx, newKey()) }},
	}

	if many, ok := s.(cache.ManyStore); ok {
		ops = append(ops,
			operation{"GetMany", func() { _, _ = many.GetMany(ctx, []string{key}) }},
			operation{"PutMany", func() { _ = many.PutMany(ctx, map[string][]byte{newKey(): []byte("1")}, longTTL) }},
		)
	}

	for _, op := range ops {
		if err := callWithin(promptReturn, op.call); err != nil {
			assert.Failf(t, "call with a cancelled context", "%s with a cancelled context %v", op.name, err)
		}
	}
}

// operation is a store call the cancelled-context case makes, under the name it reports.
type operation struct {
	name string
	call func()
}

// closedStoreReopens checks a store closed and opened again, as an app stopped and started again opens it, reads back
// a value put after reopening.
func closedStoreReopens(t *testing.T, o *openedStore) {
	o.close(t)

	if t.Failed() {
		return
	}

	o.open(t, "reopening")

	key := newKey()

	put(t, o.store, key, []byte("reopened"), longTTL)

	value, _ := get(t, o.store, key)
	assert.Equal(t, "reopened", string(value), "reading a value put after reopening")
}

// flushRemovesKeys checks flush removes every key s holds and none of other's, a second store opened with open, and a
// flush with a cancelled context returns within promptReturn.
func flushRemovesKeys(t *testing.T, s, other cache.Store) {
	keys, kept := []string{newKey(), newKey(), newKey()}, newKey()

	for _, key := range keys {
		put(t, s, key, []byte("value"), longTTL)
	}

	put(t, other, kept, []byte("kept"), longTTL)

	_, err := call("Flush", func() (struct{}, error) { return struct{}{}, s.Flush(t.Context()) })
	require.NoError(t, err, "flushing the store")

	for _, key := range keys {
		value, _ := get(t, s, key)
		assert.Nil(t, value, "reading a key after a flush")
	}

	value, _ := get(t, other, kept)
	assert.Equal(t, "kept", string(value), "reading another store's key after this one was flushed")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if callErr := callWithin(promptReturn, func() { _ = s.Flush(ctx) }); callErr != nil {
		assert.Failf(t, "call with a cancelled context", "Flush with a cancelled context %v", callErr)
	}
}

// awaitExpiry polls for key, stored for shortTTL by a write that returned at written, to read as missing, and stops t
// when a read fails, when a value reads back with no lifetime left, and when a read sent over expirySlack after the
// value's lifetime still finds it. The store had applied the write by written, so however slow its calls are, a read
// sent once shortTTL has passed since then finds nothing in a store that keeps to the lifetime.
func awaitExpiry(t *testing.T, s cache.Store, key string, written time.Time) {
	t.Helper()

	for {
		sent := time.Since(written)
		value, ttl := get(t, s, key)

		if value == nil {
			return
		}

		require.Positive(t, ttl, "the lifetime a value read back has left")
		require.LessOrEqual(t, sent, shortTTL+expirySlack,
			"a value stored for %s read back %s after its write returned", shortTTL, sent)

		time.Sleep(expiryPoll)
	}
}

// assertLifetime checks ttl, the lifetime a value stored for longTTL reports left, is no more than longTTL and more
// than longTTL less lifetimeSlack, so a lifetime read in the wrong unit fails.
func assertLifetime(t *testing.T, ttl time.Duration, msg string) {
	t.Helper()

	assert.LessOrEqual(t, ttl, longTTL, "%s, stored for %s", msg, longTTL)
	assert.Greater(t, ttl, longTTL-lifetimeSlack, "%s, stored for %s", msg, longTTL)
}

// requireLive checks a value stored for shortTTL by a write sent at sent was found, unless shortTTL has passed since,
// stopping t when it wasn't found while its lifetime still ran, and reports whether it was found.
func requireLive(t *testing.T, sent time.Time, found bool, what string) bool {
	t.Helper()

	if !found {
		elapsed := time.Since(sent)

		require.GreaterOrEqual(t, elapsed, shortTTL, "%s stored for %s read missing %s after its write was sent",
			what, shortTTL, elapsed)
	}

	return found
}

// counted is what [cache.Store.Increment] returns besides its error.
type counted struct {
	n     int64
	found bool
}

// outcome is a call's result and error, handed back from the goroutine [call] runs it in.
type outcome[T any] struct {
	value T
	err   error
}

// call runs fn within callWait and returns its result, or an error naming op when fn panics, exits its goroutine or
// doesn't return in time. The result comes back through a channel, so a call left behind that returns later writes
// nothing the caller reads.
func call[T any](op string, fn func() (T, error)) (T, error) {
	results := make(chan outcome[T], 1)

	if err := callWithin(callWait, func() {
		value, err := fn()

		results <- outcome[T]{value: value, err: err}
	}); err != nil {
		var zero T

		return zero, fmt.Errorf("%s %w", op, err)
	}

	r := <-results

	return r.value, r.err
}

// get calls [cache.Store.Get], failing t on an error.
func get(t *testing.T, s cache.Store, key string) ([]byte, time.Duration) {
	t.Helper()

	e, err := call("Get", func() (cache.Entry, error) {
		value, ttl, err := s.Get(t.Context(), key)

		return cache.Entry{Value: value, TTL: ttl}, err
	})
	require.NoError(t, err, "reading %q", key)

	return e.Value, e.TTL
}

// put calls [cache.Store.Put], failing t on an error.
func put(t *testing.T, s cache.Store, key string, value []byte, ttl time.Duration) {
	t.Helper()

	_, err := call("Put", func() (struct{}, error) { return struct{}{}, s.Put(t.Context(), key, value, ttl) })
	require.NoError(t, err, "putting %q", key)
}

// swap calls [cache.Store.CompareAndSwap] for longTTL, failing t on an error.
func swap(t *testing.T, s cache.Store, key string, old, value []byte) bool {
	t.Helper()

	ok, err := call("CompareAndSwap", func() (bool, error) {
		return s.CompareAndSwap(t.Context(), key, old, value, longTTL)
	})
	require.NoError(t, err, "swapping %q", key)

	return ok
}

// incr calls [cache.Store.Increment], failing t on an error.
func incr(t *testing.T, s cache.Store, key string, by int64) (int64, bool) {
	t.Helper()

	r, err := call("Increment", func() (counted, error) {
		n, found, err := s.Increment(t.Context(), key, by)

		return counted{n: n, found: found}, err
	})
	require.NoError(t, err, "incrementing %q", key)

	return r.n, r.found
}

// forget calls [cache.Store.Forget], failing t on an error.
func forget(t *testing.T, s cache.Store, key string) {
	t.Helper()

	_, err := call("Forget", func() (struct{}, error) { return struct{}{}, s.Forget(t.Context(), key) })
	require.NoError(t, err, "forgetting %q", key)
}

// newKey returns a key no other case or run uses.
func newKey() string {
	return "cachetest:" + rand.Text()
}
