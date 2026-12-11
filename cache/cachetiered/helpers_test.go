package cachetiered_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/cache/cachetiered"
	"go.saifmahmud.name/pkg/testing/broadcasttest"
)

// backingMode is the mode the tests register their L2, a cache.Memory they can change behind the tiered store's back,
// under.
const backingMode = "backing"

// opened is a store counting how many times it opened.
type opened struct {
	cache.Store

	opens atomic.Int32
}

// Open counts the open, then opens the store.
func (o *opened) Open(ctx context.Context) error {
	o.opens.Add(1)

	return o.Store.Open(ctx)
}

// receiverParams is the input of the hooks a test app runs its broadcast receiver with, as broadcast's ProvideRunner
// would. The Broadcaster is taken so it's built, binding the receiver's origin, before the hooks.
type receiverParams struct {
	fx.In

	Lifecycle   fx.Lifecycle
	Broadcaster *broadcast.Broadcaster
	Receiver    *broadcast.Receiver
}

// replica builds and starts an app caching in mode over backing as the backing store, linked to the other replicas
// on hub, serves its broadcast receiver, waits for it to serve, and stops it all when the test ends.
func replica(
	t *testing.T,
	hub *broadcasttest.Hub,
	backing cache.Store,
	mode string,
	cfg cachetiered.Config,
) *cache.Cache {
	t.Helper()

	var (
		c        *cache.Cache
		receiver *broadcast.Receiver
	)

	app := fxtest.New(t,
		fx.NopLogger,
		cache.Module,
		broadcast.Module,
		fx.Supply(cache.Config{Mode: mode}, cfg, broadcast.Config{Mode: "hub"}),
		broadcast.ProvideBackend("hub", hub.Backend),
		cache.ProvideStore(backingMode, func() cache.Store { return backing }),
		cachetiered.Module,
		fx.Populate(&c, &receiver),
		fx.Invoke(func(p receiverParams) {
			p.Lifecycle.Append(fx.Hook{OnStart: p.Receiver.Start, OnStop: p.Receiver.Stop})
		}),
	)

	app.RequireStart()

	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))

	var wg sync.WaitGroup

	wg.Go(func() { _ = receiver.Serve(ctx) })

	t.Cleanup(func() {
		cancel()
		wg.Wait()
		app.RequireStop()
	})

	check := receiver.Check()

	require.Eventually(t, func() bool { return check(t.Context()) == nil }, 5*time.Second, time.Millisecond)

	return c
}

// detached returns a tiered store with cfg that receives drops from the other replicas on hub, through an app
// serving a broadcast receiver with its subscriber, without cache's core, so a test opens and closes the store itself.
// Its own drops go to a spy. It waits for the receiver to serve, and stops it all when the test ends.
func detached(t *testing.T, hub *broadcasttest.Hub, cfg cachetiered.Config) *cachetiered.Store {
	t.Helper()

	s, err := cachetiered.New(cachetiered.Params{Config: cfg, Sender: &broadcasttest.Spy{}})
	require.NoError(t, err)

	var receiver *broadcast.Receiver

	app := fxtest.New(t,
		fx.NopLogger,
		broadcast.Module,
		fx.Supply(broadcast.Config{Mode: "hub"}),
		broadcast.ProvideBackend("hub", hub.Backend),
		fx.Provide(fx.Annotate(s.Subscriber, fx.ResultTags(broadcast.SubscriberGroup))),
		fx.Populate(&receiver),
		fx.Invoke(func(p receiverParams) {
			p.Lifecycle.Append(fx.Hook{OnStart: p.Receiver.Start, OnStop: p.Receiver.Stop})
		}),
	)

	app.RequireStart()

	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))

	var wg sync.WaitGroup

	wg.Go(func() { _ = receiver.Serve(ctx) })

	t.Cleanup(func() {
		cancel()
		wg.Wait()
		app.RequireStop()
	})

	check := receiver.Check()

	require.Eventually(t, func() bool { return check(t.Context()) == nil }, 5*time.Second, time.Millisecond)

	return s
}

// tiered builds and starts one replica caching in mode tiered over backing.
func tiered(t *testing.T, backing *cache.Memory, cfg cachetiered.Config) *cache.Cache {
	t.Helper()

	return replica(t, broadcasttest.NewHub(), backing, "tiered", cfg)
}

// backed returns a cache.Memory to register as the backing store.
func backed() *cache.Memory {
	return cache.NewMemory(cache.MemoryConfig{})
}

// key is the key the tests cache their string under.
const key = "greeting"

// put stores value under key in m, JSON-encoded as cache would store it, for ttl.
func put(t *testing.T, m *cache.Memory, value string, ttl time.Duration) {
	t.Helper()

	require.NoError(t, m.Put(t.Context(), key, []byte(`"`+value+`"`), ttl))
}

// read returns the string key holds through c, or "" when it holds none.
func read(t *testing.T, c *cache.Cache) string {
	t.Helper()

	v, _, err := cache.Get[string](t.Context(), c, key)
	require.NoError(t, err)

	return v
}

// meterProvider is a metric.MeterProvider whose drop failure counter is counter, recording the adds made through it.
type meterProvider struct {
	noop.MeterProvider

	counter *counter
}

// Meter returns a meter handing out the provider's counter.
func (p meterProvider) Meter(string, ...metric.MeterOption) metric.Meter {
	return meter{counter: p.counter}
}

// meter hands out its counter as the drop failure counter.
type meter struct {
	noop.Meter

	counter *counter
}

// Int64Counter returns the counter for cache.tiered.drop_failures, and a no-op for any other name.
func (m meter) Int64Counter(name string, _ ...metric.Int64CounterOption) (metric.Int64Counter, error) {
	if name != "cache.tiered.drop_failures" {
		return noop.Int64Counter{}, nil
	}

	return m.counter, nil
}

// counter sums what's added to it.
type counter struct {
	noop.Int64Counter

	n atomic.Int64
}

// Add adds incr.
func (c *counter) Add(_ context.Context, incr int64, _ ...metric.AddOption) {
	c.n.Add(incr)
}

// syncBuffer is a bytes.Buffer safe for concurrent use, for a log handler.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends p.
func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

// count returns how many times s was written so far.
func (b *syncBuffer) count(s string) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	return strings.Count(b.buf.String(), s)
}

// textLogger returns a logger writing text records to b.
func textLogger(b *syncBuffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(b, nil))
}
