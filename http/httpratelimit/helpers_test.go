package httpratelimit_test

import (
	"bytes"
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/http/httpratelimit"
)

var _ cache.Layered = (*staleLayer)(nil)

// app is what a test builds limiters from: caches over its stores and the lifecycle that opens them.
type app struct {
	lc     *fxtest.Lifecycle
	caches *cache.Caches
	logs   *logs
	reader *sdkmetric.ManualReader
	meter  *sdkmetric.MeterProvider
}

// newApp returns an app over stores, plus a memory instance named memory, the default cache's, that hasn't started.
func newApp(t *testing.T, stores ...cache.NamedStore) *app {
	t.Helper()

	lc := fxtest.NewLifecycle(t)

	stores = append(stores, cache.NamedStore{Name: "memory", Store: cache.NewMemory(cache.MemoryConfig{})})

	caches, err := cache.NewCaches(cache.CachesParams{Lifecycle: lc, Stores: stores})
	require.NoError(t, err)

	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	t.Cleanup(func() { require.NoError(t, meter.Shutdown(context.WithoutCancel(t.Context()))) })

	return &app{lc: lc, caches: caches, logs: &logs{}, reader: reader, meter: meter}
}

// limiters returns Limiters over cfg declaring names, with the memory instance's cache as the default cache.
func (a *app) limiters(t *testing.T, cfg httpratelimit.Config, names ...string) *httpratelimit.Limiters {
	t.Helper()

	return a.limitersWith(t, httpratelimit.Settings{}, cfg, names...)
}

// limitersWith returns Limiters with s over cfg declaring names, with the memory instance's cache as the default
// cache.
func (a *app) limitersWith(
	t *testing.T,
	s httpratelimit.Settings,
	cfg httpratelimit.Config,
	names ...string,
) *httpratelimit.Limiters {
	t.Helper()

	def, err := a.caches.Cache("memory")
	require.NoError(t, err)

	l, err := httpratelimit.New(s, httpratelimit.Params{
		Lifecycle:     a.lc,
		Config:        cfg,
		Declared:      names,
		Caches:        a.caches,
		Cache:         def,
		Logger:        a.logs.logger(),
		MeterProvider: a.meter,
	})
	require.NoError(t, err)

	return l
}

// limiter returns the limiter named name from l.
func limiter(t *testing.T, l *httpratelimit.Limiters, name string) *httpratelimit.Limiter {
	t.Helper()

	lim, err := l.Limiter(name)
	require.NoError(t, err)

	return lim
}

// start starts the app, stopping it when the test ends.
func (a *app) start(t *testing.T) {
	t.Helper()

	a.lc.RequireStart()
	t.Cleanup(a.lc.RequireStop)
}

// decisions returns the decisions counted so far, as "limiter/outcome".
func (a *app) decisions(t *testing.T) map[string]int64 {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, a.reader.Collect(t.Context(), &rm))

	out := map[string]int64{}

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			sum, ok := m.Data.(metricdata.Sum[int64])

			if m.Name != "httpratelimit.decisions" || !ok {
				continue
			}

			for _, dp := range sum.DataPoints {
				name, _ := dp.Attributes.Value("limiter")
				outcome, _ := dp.Attributes.Value("outcome")
				out[name.AsString()+"/"+outcome.AsString()] += dp.Value
			}
		}
	}

	return out
}

// allow sends n requests for key through l one after another, returning how many were allowed.
func allow(t *testing.T, l *httpratelimit.Limiter, key string, n int) int {
	t.Helper()

	allowed := 0

	for range n {
		d, err := l.Allow(t.Context(), key)
		require.NoError(t, err)

		if d.Allowed {
			allowed++
		}
	}

	return allowed
}

// logs is a logger's output, safe for concurrent use.
type logs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends p.
func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.buf.Write(p)
}

// String returns what was written so far.
func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.buf.String()
}

// logger returns a text logger writing to l at every level.
func (l *logs) logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// staleLayer is a layered store whose copies go stale: it keeps a copy of the first value it writes to each key and
// answers reads from it, as a layer whose drops for other replicas' writes never arrive. Every write goes to the store
// beneath.
type staleLayer struct {
	under string
	store cache.Store

	mu     sync.Mutex
	copies map[string][]byte
}

// newStaleLayer returns a staleLayer over the instance named under.
func newStaleLayer(under string) *staleLayer {
	return &staleLayer{under: under, copies: map[string][]byte{}}
}

// stale returns how many of the layer's copies differ from what the store beneath holds.
func (s *staleLayer) stale(t *testing.T) int {
	t.Helper()

	s.mu.Lock()
	defer s.mu.Unlock()

	n := 0

	for key, b := range s.copies {
		current, _, err := s.store.Get(t.Context(), key)
		require.NoError(t, err)

		if !bytes.Equal(current, b) {
			n++
		}
	}

	return n
}

func (s *staleLayer) Under() string { return s.under }

func (s *staleLayer) OpenOver(_ context.Context, under cache.Store) error {
	s.store = under

	return nil
}

func (*staleLayer) Open(context.Context) error { return nil }

func (*staleLayer) Close(context.Context) error { return nil }

func (s *staleLayer) Get(ctx context.Context, key string) ([]byte, time.Duration, error) {
	s.mu.Lock()
	b, ok := s.copies[key]
	s.mu.Unlock()

	if ok {
		return b, time.Minute, nil
	}

	return s.store.Get(ctx, key)
}

func (s *staleLayer) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	return s.store.Put(ctx, key, value, ttl)
}

func (s *staleLayer) CompareAndSwap(ctx context.Context, key string, old, value []byte, ttl time.Duration) (bool,
	error,
) {
	swapped, err := s.store.CompareAndSwap(ctx, key, old, value, ttl)

	if swapped && value != nil {
		s.mu.Lock()

		if _, ok := s.copies[key]; !ok {
			s.copies[key] = value
		}

		s.mu.Unlock()
	}

	return swapped, err
}

func (s *staleLayer) Increment(ctx context.Context, key string, by int64) (int64, bool, error) {
	return s.store.Increment(ctx, key, by)
}

func (s *staleLayer) Forget(ctx context.Context, key string) error { return s.store.Forget(ctx, key) }

func (s *staleLayer) Flush(ctx context.Context) error { return s.store.Flush(ctx) }
