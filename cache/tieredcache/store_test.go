package tieredcache_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/cache/tieredcache"
	"go.saifmahmud.name/pkg/testing/broadcasttest"
	"go.saifmahmud.name/pkg/testing/cachetest"
)

var (
	_ cache.Layered   = (*tieredcache.Store)(nil)
	_ cache.ManyStore = (*tieredcache.Store)(nil)
)

func TestConformanceOverMemory(t *testing.T) {
	t.Parallel()

	cachetest.Conformance(t, func(t *testing.T) cache.Store {
		t.Helper()

		c, err := tieredcache.New(tieredcache.Params{
			Name:     tieredName,
			Settings: tieredcache.InstanceSettings{Under: "memory"},
			Sender:   &broadcasttest.Spy{},
		})
		require.NoError(t, err)

		return c
	})
}

func TestAFailedBroadcastDoesntFailTheWrite(t *testing.T) {
	t.Parallel()

	spy := &broadcasttest.Spy{}
	failures := &counter{}

	var logs syncBuffer

	s, err := tieredcache.New(tieredcache.Params{
		Name:          "app",
		Settings:      tieredcache.InstanceSettings{Under: backingMode},
		Sender:        spy,
		MeterProvider: meterProvider{counter: failures},
		Logger:        textLogger(&logs),
	})
	require.NoError(t, err)

	backing := backed()

	require.NoError(t, s.OpenOver(t.Context(), backing))

	spy.SetError(errors.New("redis down"))

	for range 3 {
		require.NoError(t, s.Put(t.Context(), "greeting", []byte(`"hello"`), time.Minute), "the write succeeds")
	}

	got, _, err := backing.Get(t.Context(), "greeting")
	require.NoError(t, err)
	assert.JSONEq(t, `"hello"`, string(got), "the value reads back from L2")

	// Drops go out on goroutines of their own, so each phase closes its store, which waits for its drops in flight,
	// and the next phase opens it again, whose run of failures carries over.
	require.NoError(t, s.Close(t.Context()))
	assert.Equal(t, int64(3), failures.n.Load(), "every failed drop is counted")
	assert.Equal(t, []string{"app"}, failures.instanceNames(), "counted under the instance's name")
	assert.Equal(t, 1, logs.count("broadcasting cache drop"), "logged once per run of failures")
	assert.Equal(t, 1, logs.count("cache.instance=app"), "the log names the instance")

	spy.SetError(nil)

	require.NoError(t, s.OpenOver(t.Context(), backing))
	require.NoError(t, s.Forget(t.Context(), "greeting"))
	require.NoError(t, s.Close(t.Context()))

	spy.SetError(errors.New("redis down"))

	require.NoError(t, s.OpenOver(t.Context(), backing))
	require.NoError(t, s.Put(t.Context(), "greeting", []byte(`"hello"`), time.Minute))
	require.NoError(t, s.Close(t.Context()))
	assert.Equal(t, 2, logs.count("broadcasting cache drop"), "a success ends the run")

	calls := spy.Calls()

	require.NotEmpty(t, calls)
	assert.Equal(t, tieredcache.Topic, calls[0].Topic)

	sent, err := json.Marshal(calls[0].Value)
	require.NoError(t, err)
	assert.JSONEq(t, `{"keys":["greeting"],"under":"backing"}`, string(sent), "the drop names the instance beneath")
}

func TestCountersAndSwapsGoToL2(t *testing.T) {
	t.Parallel()

	spy := &broadcasttest.Spy{}

	s, err := tieredcache.New(
		tieredcache.Params{Name: tieredName, Settings: tieredcache.InstanceSettings{Under: backingMode}, Sender: spy},
	)
	require.NoError(t, err)

	backing := backed()

	require.NoError(t, s.OpenOver(t.Context(), backing))

	require.NoError(t, s.Put(t.Context(), "hits", []byte("1"), time.Minute))

	n, ok, err := s.Increment(t.Context(), "hits", 1)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, int64(2), n)

	// L2 changed behind the store's back: a copy of 2 left in L1 would hide it.
	require.NoError(t, backing.Put(t.Context(), "hits", []byte("7"), time.Minute))

	got, _, err := s.Get(t.Context(), "hits")
	require.NoError(t, err)
	assert.Equal(t, "7", string(got), "the increment dropped the copy")

	swapped, err := s.CompareAndSwap(t.Context(), "hits", []byte("7"), []byte("8"), time.Minute)
	require.NoError(t, err)
	require.True(t, swapped)

	require.NoError(t, backing.Put(t.Context(), "hits", []byte("9"), time.Minute))

	got, _, err = s.Get(t.Context(), "hits")
	require.NoError(t, err)
	assert.Equal(t, "9", string(got), "the swap dropped the copy")

	require.NoError(t, s.Close(t.Context()), "closing waits for the drops in flight")
	assert.Len(t, spy.Calls(), 3, "the put, the increment and the swap each broadcast a drop")
}

func TestOpenAloneFails(t *testing.T) {
	t.Parallel()

	s, err := tieredcache.New(tieredcache.Params{Name: tieredName, Sender: &broadcasttest.Spy{}})
	require.NoError(t, err)

	err = s.Open(t.Context())
	require.ErrorIs(t, err, tieredcache.ErrOpenedAlone)
}

func TestACopyReportsTheLifetimeItsValueHasLeft(t *testing.T) {
	t.Parallel()

	s, err := tieredcache.New(
		tieredcache.Params{
			Name:     tieredName,
			Settings: tieredcache.InstanceSettings{Under: backingMode},
			Sender:   &broadcasttest.Spy{},
		},
	)
	require.NoError(t, err)

	backing := backed()

	require.NoError(t, s.OpenOver(t.Context(), backing))

	put(t, backing, "hello", time.Minute)

	_, ttl, err := s.Get(t.Context(), "greeting")
	require.NoError(t, err)
	require.Greater(t, ttl, 50*time.Second, "read from L2")

	require.NoError(t, backing.Forget(t.Context(), "greeting"))

	got, ttl, err := s.Get(t.Context(), "greeting")
	require.NoError(t, err)
	require.JSONEq(t, `"hello"`, string(got), "read from L1")
	assert.Greater(t, ttl, 50*time.Second, "beyond the L1 cap: the lifetime the value has left in L2")
	assert.LessOrEqual(t, ttl, time.Minute)
}

func TestConcurrentWritersLeaveL1InStepWithL2(t *testing.T) {
	t.Parallel()

	s, err := tieredcache.New(
		tieredcache.Params{
			Name:     tieredName,
			Settings: tieredcache.InstanceSettings{Under: backingMode},
			Sender:   &broadcasttest.Spy{},
		},
	)
	require.NoError(t, err)

	backing := backed()

	require.NoError(t, s.OpenOver(t.Context(), backing))

	for round := range 500 {
		var wg sync.WaitGroup

		for _, v := range []string{"1", "2"} {
			wg.Go(func() {
				for range 20 {
					_ = s.Put(t.Context(), "count", []byte(v), time.Minute)
				}
			})
		}

		wg.Wait()

		want, _, wantErr := backing.Get(t.Context(), "count")
		require.NoError(t, wantErr)

		got, _, gotErr := s.Get(t.Context(), "count")
		require.NoError(t, gotErr)
		require.Equal(t, string(want), string(got), "round %d: L1 holds what L2 holds", round)
	}
}

// ctxSender records, for each broadcast, the error its context had ended with, if any.
type ctxSender struct {
	mu    sync.Mutex
	ended []error
}

// Broadcast records ctx's error.
func (s *ctxSender) Broadcast(ctx context.Context, _ string, _ any) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.ended = append(s.ended, ctx.Err())

	return ctx.Err()
}

// cancelAfterPut is a store that cancels the caller's context once a put has reached the store beneath, as a request
// ending right after L2 accepted its write would.
type cancelAfterPut struct {
	cache.Store

	cancel context.CancelFunc
}

// Put puts, then cancels.
func (s cancelAfterPut) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	err := s.Store.Put(ctx, key, value, ttl)

	s.cancel()

	return err
}

func TestADropOutlivesItsCallersContext(t *testing.T) {
	t.Parallel()

	sender := &ctxSender{}
	failures := &counter{}

	s, err := tieredcache.New(tieredcache.Params{
		Name:          tieredName,
		Settings:      tieredcache.InstanceSettings{Under: backingMode},
		Sender:        sender,
		MeterProvider: meterProvider{counter: failures},
	})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	require.NoError(t, s.OpenOver(t.Context(), cancelAfterPut{Store: backed(), cancel: cancel}))

	require.NoError(t, s.Put(ctx, key, []byte(`"hello"`), time.Minute))
	require.NoError(t, s.Close(t.Context()), "closing waits for the drop in flight")

	require.Len(t, sender.ended, 1)
	require.NoError(t, sender.ended[0], "the drop went out on a context the caller's leaving didn't end")
	assert.Zero(t, failures.n.Load())
}

func TestOnlyChangesThatMayHaveWrittenBroadcast(t *testing.T) {
	t.Parallel()

	spy := &broadcasttest.Spy{}

	s, err := tieredcache.New(
		tieredcache.Params{Name: tieredName, Settings: tieredcache.InstanceSettings{Under: backingMode}, Sender: spy},
	)
	require.NoError(t, err)

	backing := backed()

	require.NoError(t, s.OpenOver(t.Context(), backing))

	require.NoError(t, backing.Put(t.Context(), "word", []byte(`"abc"`), time.Minute))
	require.NoError(t, backing.Put(t.Context(), "max", []byte("9223372036854775807"), time.Minute))

	_, _, err = s.Increment(t.Context(), "word", 1)
	require.ErrorIs(t, err, cache.ErrNotInteger)

	_, _, err = s.Increment(t.Context(), "max", 1)
	require.ErrorIs(t, err, cache.ErrOverflow)

	_, found, err := s.Increment(t.Context(), "missing", 1)
	require.NoError(t, err)
	require.False(t, found)

	swapped, err := s.CompareAndSwap(t.Context(), "word", []byte(`"xyz"`), []byte(`"new"`), time.Minute)
	require.NoError(t, err)
	require.False(t, swapped)

	require.NoError(t, s.PutMany(t.Context(), map[string][]byte{}, time.Minute))
	require.NoError(t, s.Close(t.Context()), "closing waits for any drop in flight")

	assert.Empty(t, spy.Calls(), "nothing changed, so nothing is broadcast")

	failing := errors.New("redis down")

	require.NoError(t, s.OpenOver(t.Context(), failingStore{Store: backing, err: failing}))

	_, _, err = s.Increment(t.Context(), "word", 1)
	require.ErrorIs(t, err, failing)

	_, err = s.CompareAndSwap(t.Context(), "word", nil, []byte(`"new"`), time.Minute)
	require.ErrorIs(t, err, failing)
	require.NoError(t, s.Close(t.Context()), "closing waits for the drops in flight")

	assert.Len(t, spy.Calls(), 2, "an unknown outcome may have written, so each broadcasts")
}

// failingStore is a store whose increments and swaps fail with err, an outcome the caller can't know.
type failingStore struct {
	cache.Store

	err error
}

// Increment fails.
func (s failingStore) Increment(context.Context, string, int64) (int64, bool, error) {
	return 0, false, s.err
}

// CompareAndSwap fails.
func (s failingStore) CompareAndSwap(context.Context, string, []byte, []byte, time.Duration) (bool, error) {
	return false, s.err
}

// blockingSender holds every broadcast until release is closed or the broadcast's context ends.
type blockingSender struct {
	release chan struct{}
}

// Broadcast waits.
func (s blockingSender) Broadcast(ctx context.Context, _ string, _ any) error {
	select {
	case <-s.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestAHungBroadcastDoesntHoldUpWrites(t *testing.T) {
	t.Parallel()

	sender := blockingSender{release: make(chan struct{})}

	s, err := tieredcache.New(
		tieredcache.Params{
			Name:     tieredName,
			Settings: tieredcache.InstanceSettings{Under: backingMode},
			Sender:   sender,
		},
	)
	require.NoError(t, err)

	backing := backed()

	require.NoError(t, s.OpenOver(t.Context(), backing))

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	began := time.Now()

	require.NoError(t, s.Put(ctx, key, []byte(`"hello"`), time.Minute))
	assert.Less(t, time.Since(began), time.Second, "the write returns without waiting for its drop")

	got, _, err := backing.Get(t.Context(), key)
	require.NoError(t, err)
	assert.JSONEq(t, `"hello"`, string(got))

	closed := make(chan error, 1)

	go func() { closed <- s.Close(t.Context()) }()

	select {
	case <-closed:
		require.FailNow(t, "Close returned while a drop was still in flight")
	case <-time.After(100 * time.Millisecond):
	}

	close(sender.release)

	select {
	case closeErr := <-closed:
		require.NoError(t, closeErr)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "Close didn't return once the drop was sent")
	}
}

// duringGet is a store that runs during once, the first time a read of key reaches it, after reading, so a change lands
// between the tiered store's read of L2 and its copy into L1.
type duringGet struct {
	cache.Store

	key    string
	during func()
	once   sync.Once
}

// Get reads, then runs during the first time key is read.
func (s *duringGet) Get(ctx context.Context, k string) ([]byte, time.Duration, error) {
	value, ttl, err := s.Store.Get(ctx, k)

	if k == s.key {
		s.once.Do(s.during)
	}

	return value, ttl, err
}

func TestAChangeToAnotherKeyKeepsAConcurrentReadsCopy(t *testing.T) {
	t.Parallel()

	s, err := tieredcache.New(
		tieredcache.Params{
			Name:     tieredName,
			Settings: tieredcache.InstanceSettings{Under: backingMode},
			Sender:   &broadcasttest.Spy{},
		},
	)
	require.NoError(t, err)

	backing := backed()
	under := &duringGet{Store: backing, key: key}

	require.NoError(t, s.OpenOver(t.Context(), under))

	// Another key in a stripe of its own, so its change doesn't discard the read's copy.
	other := "other"

	for i := 0; tieredcache.Stripe(s, other) == tieredcache.Stripe(s, key); i++ {
		other = "other-" + strconv.Itoa(i)
	}

	under.during = func() {
		assert.NoError(t, s.Put(t.Context(), other, []byte("1"), time.Minute))
	}

	put(t, backing, "old", time.Minute)

	got, _, err := s.Get(t.Context(), key)
	require.NoError(t, err)
	require.JSONEq(t, `"old"`, string(got))

	put(t, backing, "changed", time.Minute)

	got, _, err = s.Get(t.Context(), key)
	require.NoError(t, err)
	assert.JSONEq(t, `"old"`, string(got), "the copy survived the change to another key")

	under.once = sync.Once{}

	require.NoError(t, s.Forget(t.Context(), key))
	put(t, backing, "batched", time.Minute)

	entries, err := s.GetMany(t.Context(), []string{key})
	require.NoError(t, err)
	require.JSONEq(t, `"batched"`, string(entries[0].Value))

	put(t, backing, "changed", time.Minute)

	got, _, err = s.Get(t.Context(), key)
	require.NoError(t, err)
	assert.JSONEq(t, `"batched"`, string(got), "the batched read's copy survived the change to another key")
}

func TestANeverOpenedStoreFailsItsCallsAndClosesQuietly(t *testing.T) {
	t.Parallel()

	s, err := tieredcache.New(
		tieredcache.Params{
			Name:     tieredName,
			Settings: tieredcache.InstanceSettings{Under: backingMode},
			Sender:   &broadcasttest.Spy{},
		},
	)
	require.NoError(t, err)

	calls := map[string]func() error{
		"get": func() error {
			_, _, getErr := s.Get(t.Context(), key)

			return getErr
		},
		"get many": func() error {
			_, getErr := s.GetMany(t.Context(), []string{key})

			return getErr
		},
		"put": func() error {
			return s.Put(t.Context(), key, []byte(`"v"`), time.Minute)
		},
		"put many": func() error {
			return s.PutMany(t.Context(), map[string][]byte{key: []byte(`"v"`)}, time.Minute)
		},
		"compare-and-swap": func() error {
			_, swapErr := s.CompareAndSwap(t.Context(), key, nil, []byte(`"v"`), time.Minute)

			return swapErr
		},
		"increment": func() error {
			_, _, incrementErr := s.Increment(t.Context(), key, 1)

			return incrementErr
		},
		"forget": func() error {
			return s.Forget(t.Context(), key)
		},
		"flush": func() error {
			return s.Flush(t.Context())
		},
	}

	for name, call := range calls {
		require.NotPanics(t, func() { require.Error(t, call(), name) }, name)
	}

	require.NotPanics(t, func() { require.NoError(t, s.Close(t.Context())) })
}

func TestReopeningStartsWithAnEmptyL1AndTakesDrops(t *testing.T) {
	t.Parallel()

	hub := broadcasttest.NewHub()
	backing := backed()
	other := replica(t, hub, backing, tieredName, tieredcache.InstanceSettings{Under: backingMode})
	s := detached(t, hub, tieredcache.InstanceSettings{Under: backingMode})

	value := func() string {
		got, _, err := s.Get(t.Context(), key)
		require.NoError(t, err)

		return string(got)
	}

	require.NoError(t, s.OpenOver(t.Context(), backing))
	put(t, backing, "old", time.Minute)
	require.JSONEq(t, `"old"`, value(), "the read copies the value into L1")
	require.NoError(t, s.Close(t.Context()))

	put(t, backing, "new", time.Minute)

	require.NoError(t, s.OpenOver(t.Context(), backing))
	assert.JSONEq(t, `"new"`, value(), "the reopened store's L1 starts empty")

	require.NoError(t, other.Put(t.Context(), key, "newest", time.Minute))
	assert.Eventually(t, func() bool {
		return value() == `"newest"`
	}, 5*time.Second, time.Millisecond, "another replica's drop reaches the reopened store")
	require.NoError(t, s.Close(t.Context()))
}

func TestAHandBuiltStoreAppliesOnlyDropsNamingItsInstance(t *testing.T) {
	t.Parallel()

	hub := broadcasttest.NewHub()
	backing := backed()
	s := detached(t, hub, tieredcache.InstanceSettings{Under: backingMode})
	send := sender(t, hub)

	require.NoError(t, s.OpenOver(t.Context(), backing))
	t.Cleanup(func() { _ = s.Close(context.WithoutCancel(t.Context())) })

	value := func(k string) string {
		got, _, err := s.Get(t.Context(), k)
		require.NoError(t, err)

		return string(got)
	}

	for _, k := range []string{"other", "none", "capitals", "named"} {
		require.NoError(t, backing.Put(t.Context(), k, []byte(`"old"`), time.Minute))
		require.JSONEq(t, `"old"`, value(k), "copied into L1")
		require.NoError(t, backing.Put(t.Context(), k, []byte(`"new"`), time.Minute))
	}

	// The drops to ignore go first, so once the last one has landed they've arrived too.
	for _, d := range []struct{ key, under string }{
		{"other", "elsewhere"},
		{"none", ""},
		{"capitals", "BACKING"},
		{"named", backingMode},
	} {
		require.NoError(
			t,
			send.Broadcast(t.Context(), tieredcache.Topic, map[string]any{"keys": []string{d.key}, "under": d.under}),
		)
	}

	require.Eventually(t, func() bool { return value("named") == `"new"` }, 5*time.Second, time.Millisecond,
		"a drop naming the store's instance lands")

	assert.JSONEq(t, `"old"`, value("other"), "a drop naming another instance is ignored")
	assert.JSONEq(t, `"old"`, value("none"), "a drop naming no instance is ignored")
	assert.JSONEq(t, `"old"`, value("capitals"), "a drop naming the instance in capitals is ignored")
}

func TestAHandBuiltStoreNamingNoInstanceAppliesDropsNamingNone(t *testing.T) {
	t.Parallel()

	hub := broadcasttest.NewHub()
	backing := backed()
	s := detached(t, hub, tieredcache.InstanceSettings{})
	send := sender(t, hub)

	require.NoError(t, s.OpenOver(t.Context(), backing))
	t.Cleanup(func() { _ = s.Close(context.WithoutCancel(t.Context())) })

	value := func() string {
		got, _, err := s.Get(t.Context(), key)
		require.NoError(t, err)

		return string(got)
	}

	put(t, backing, "old", time.Minute)
	require.JSONEq(t, `"old"`, value(), "copied into L1")
	put(t, backing, "new", time.Minute)

	require.NoError(t, send.Broadcast(t.Context(), tieredcache.Topic, map[string]any{"keys": []string{key}}))

	assert.Eventually(t, func() bool { return value() == `"new"` }, 5*time.Second, time.Millisecond,
		"a drop naming no instance lands on a store naming none")
}

func TestNewRequiresAnInstanceName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "a:b", "a b", "App", "app.v2"} {
		_, err := tieredcache.New(tieredcache.Params{Name: name, Sender: &broadcasttest.Spy{}})

		require.ErrorIs(t, err, cache.ErrInvalidName, "%q", name)
	}

	for _, name := range []string{"app", "app-2", "app_2"} {
		_, err := tieredcache.New(tieredcache.Params{Name: name, Sender: &broadcasttest.Spy{}})

		require.NoError(t, err, "%q", name)
	}
}
