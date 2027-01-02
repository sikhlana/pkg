package broadcast_test

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"google.golang.org/protobuf/proto"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/broadcast/framepb"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/kernelrun"
)

//go:generate sh -c "cd testdata && buf generate && mv gen/frame.pb.go ../fixture_frame_test.go && rm -r gen"

// fakeName is the name tests register a hub's backend under, and "fake" what its spans and metrics say.
const fakeName = "fake"

// errBroken is the failure tests make a hub's halves return.
var errBroken = errors.New("broken backend")

// hub is an in-memory transport linking every backend it hands out, as replicas of one service. It delivers each
// published frame to every subscription on its topic, the sender's own included, synchronously, so a frame a
// subscription receives has been delivered by the time Publish returns. A subscription that isn't serving yet holds
// its frames until it serves.
type hub struct {
	mu     sync.Mutex
	subs   []*fakeSub
	frames [][]byte

	// silent accepts publishes and delivers nothing.
	silent atomic.Bool

	// pubClosed is set once a publish half closes, and publishAfterClose counts publishes that ran after it.
	pubClosed         atomic.Bool
	publishAfterClose atomic.Int32

	publishErr    error
	openPubErr    error
	openSubErr    error
	built         atomic.Int32
	publishOpens  atomic.Int32
	subOpens      atomic.Int32
	openedTopics  [][]string
	openedTopicMu sync.Mutex
}

// fakeBackend is a backend on a hub.
type fakeBackend struct {
	h *hub
}

// fakePub is a fakeBackend's publish half.
type fakePub struct {
	h *hub
}

// fakeSub is a fakeBackend's subscribe half.
type fakeSub struct {
	h       *hub
	topics  []string
	mu      sync.Mutex
	pending [][]byte
	deliver func(context.Context, []byte)
}

// backend returns a new backend on h, counting each one built.
func (h *hub) backend() broadcast.Backend {
	h.built.Add(1)

	return fakeBackend{h: h}
}

// factory returns what builds h's backends, for broadcast.ProvideBackend.
func (h *hub) factory() func(struct{}) broadcast.Backend {
	return func(struct{}) broadcast.Backend { return h.backend() }
}

// named returns a new backend on h as a Broadcaster or a Receiver built by hand takes it.
func named(h *hub) broadcast.NamedBackend {
	return broadcast.NamedBackend{Name: fakeName, Backend: h.backend()}
}

// noBackends is the backend sections of an app whose backends take none.
type noBackends struct{}

// provideConfig gives broadcast cfg, as an app's own constructor does.
func provideConfig[S any](cfg broadcast.Config[S]) fx.Option {
	return broadcast.ProvideConfig(func() broadcast.Config[S] { return cfg })
}

// picking gives broadcast a config that picks backend and holds no sections.
func picking(backend string) fx.Option {
	return provideConfig(broadcast.Config[noBackends]{Backend: backend})
}

// heartbeats returns how many heartbeats were published on h.
func (h *hub) heartbeats(t *testing.T) int {
	t.Helper()

	h.mu.Lock()
	defer h.mu.Unlock()

	n := 0

	for _, b := range h.frames {
		var f framepb.Frame

		require.NoError(t, proto.Unmarshal(b, &f))

		if f.GetTopic() == broadcast.HeartbeatTopic {
			n++
		}
	}

	return n
}

// published returns the frames published on h, decoded, skipping heartbeats.
func (h *hub) published(t *testing.T) []*framepb.Frame {
	t.Helper()

	h.mu.Lock()
	defer h.mu.Unlock()

	var frames []*framepb.Frame

	for _, b := range h.frames {
		var f framepb.Frame

		require.NoError(t, proto.Unmarshal(b, &f))

		if f.GetTopic() != broadcast.HeartbeatTopic {
			frames = append(frames, &f)
		}
	}

	return frames
}

// serving reports whether every subscription on h serves, so a frame published from now on isn't held.
func (h *hub) serving() bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	return !slices.ContainsFunc(h.subs, func(s *fakeSub) bool {
		s.mu.Lock()
		defer s.mu.Unlock()

		return s.deliver == nil
	})
}

// inject delivers raw bytes on topic to every subscription on it, as a backend carrying them would.
func (h *hub) inject(ctx context.Context, topic string, b []byte) {
	h.mu.Lock()
	subs := slices.Clone(h.subs)
	h.mu.Unlock()

	for _, s := range subs {
		if slices.Contains(s.topics, topic) {
			s.receive(ctx, b)
		}
	}
}

// OpenPublisher returns a publish half on the hub.
func (c fakeBackend) OpenPublisher(context.Context) (broadcast.Publisher, error) {
	c.h.publishOpens.Add(1)

	if c.h.openPubErr != nil {
		return nil, c.h.openPubErr
	}

	return fakePub(c), nil
}

// OpenSubscriber returns a subscribe half on the hub for topics.
func (c fakeBackend) OpenSubscriber(_ context.Context, topics []string) (broadcast.Subscription, error) {
	c.h.subOpens.Add(1)

	if c.h.openSubErr != nil {
		return nil, c.h.openSubErr
	}

	c.h.openedTopicMu.Lock()
	c.h.openedTopics = append(c.h.openedTopics, topics)
	c.h.openedTopicMu.Unlock()

	s := &fakeSub{h: c.h, topics: topics}

	c.h.mu.Lock()
	c.h.subs = append(c.h.subs, s)
	c.h.mu.Unlock()

	return s, nil
}

// Publish records frame and delivers it to every subscription on topic, unless the hub is silent.
func (p fakePub) Publish(ctx context.Context, topic string, frame []byte) error {
	if p.h.pubClosed.Load() {
		p.h.publishAfterClose.Add(1)
	}

	if p.h.publishErr != nil {
		return p.h.publishErr
	}

	if !p.h.silent.Load() {
		p.h.inject(ctx, topic, frame)
	}

	// Recorded once delivered, so a test that sees a frame recorded knows every subscription has it.
	p.h.mu.Lock()
	p.h.frames = append(p.h.frames, frame)
	p.h.mu.Unlock()

	return nil
}

// Close marks the hub's publish half closed.
func (p fakePub) Close(context.Context) error {
	p.h.pubClosed.Store(true)

	return nil
}

// receive delivers b now when the subscription serves, or holds it until it does.
func (s *fakeSub) receive(ctx context.Context, b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.deliver == nil {
		s.pending = append(s.pending, b)

		return
	}

	s.deliver(ctx, b)
}

// Serve delivers held frames, then every frame received, until ctx ends.
func (s *fakeSub) Serve(ctx context.Context, deliver func(context.Context, []byte)) error {
	s.mu.Lock()

	for _, b := range s.pending {
		deliver(ctx, b)
	}

	s.pending = nil
	s.deliver = deliver
	s.mu.Unlock()

	<-ctx.Done()

	s.mu.Lock()
	s.deliver = nil
	s.mu.Unlock()

	return nil
}

// Close removes the subscription from the hub.
func (s *fakeSub) Close(context.Context) error {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()

	s.h.subs = slices.DeleteFunc(s.h.subs, func(o *fakeSub) bool { return o == s })

	return nil
}

// replica is a started test app's broadcast values.
type replica struct {
	Broadcaster *broadcast.Broadcaster
	Sender      broadcast.Sender
	Receiver    *broadcast.Receiver
}

// runnersParams collects a test app's kernelrun runners, and the hub it's on, if any.
type runnersParams struct {
	fx.In

	Runners []kernelrun.Runner `group:"kernelrun:runner"`
	Hub     *hub               `optional:"true"`
}

// app is a started test app whose runners the test runs.
type app struct {
	replica

	hub     *hub
	runners []kernelrun.Runner
	base    context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// build builds and starts an app of opts under fxtest, without running its runners, and stops it when the test ends.
func build(t *testing.T, opts ...fx.Option) *app {
	t.Helper()

	a := &app{base: context.WithoutCancel(t.Context()), cancel: func() {}}
	fxApp := fxtest.New(t,
		fx.NopLogger,
		fx.Options(opts...),
		fx.Populate(&a.Broadcaster, &a.Sender, &a.Receiver),
		fx.Invoke(func(p runnersParams) { a.runners, a.hub = p.Runners, p.Hub }),
	)

	fxApp.RequireStart()
	t.Cleanup(func() {
		a.stopRunning()
		fxApp.RequireStop()
	})

	return a
}

// run runs the app's runners in the background.
func (a *app) run() {
	ctx, cancel := context.WithCancel(a.base)

	a.cancel = cancel

	for _, rn := range a.runners {
		a.wg.Go(func() { _ = rn.Func(ctx) })
	}
}

// waitServing waits for the app's receiver to serve, and for its hub's subscriptions to. The receiver says it serves
// just before it serves its subscription, and the hub holds a frame published in between until later.
func (a *app) waitServing(t *testing.T) {
	t.Helper()

	check := a.Receiver.Check()

	require.Eventually(t, func() bool {
		return check(t.Context()) == nil && (a.hub == nil || a.hub.serving())
	}, 5*time.Second, time.Millisecond)
}

// stopRunning ends the app's runners and waits for them.
func (a *app) stopRunning() {
	a.cancel()
	a.wg.Wait()
}

// start builds and starts an app of opts, runs its runners and, when it has one, waits for its receiver to serve.
func start(t *testing.T, opts ...fx.Option) replica {
	t.Helper()

	a := build(t, opts...)

	a.run()

	if len(a.runners) > 0 {
		a.waitServing(t)
	}

	return a.replica
}

// buildErr builds an app of opts and starts it, returning the first error.
func buildErr(t *testing.T, opts ...fx.Option) error {
	t.Helper()

	app := fx.New(
		fx.NopLogger,
		fx.Options(opts...),
		fx.Invoke(func(*broadcast.Broadcaster, *broadcast.Receiver, runnersParams) {}),
	)

	if err := app.Err(); err != nil {
		return err
	}

	if err := app.Start(t.Context()); err != nil {
		return err
	}

	return app.Stop(t.Context())
}

// unusedErr returns what an app of broadcast's Module and opts, which uses nothing of it, fails with as it's built, or nil.
func unusedErr(opts ...fx.Option) error {
	return fx.New(append([]fx.Option{fx.NopLogger, broadcast.Module}, opts...)...).Err()
}

// on returns the options of an app on backend: the Module, h, its backend, registered as fakeName, and the local backend.
func on(h *hub, backend string, opts ...fx.Option) fx.Option {
	return fx.Options(append([]fx.Option{
		broadcast.Module,
		picking(backend),
		fx.Supply(h),
		broadcast.ProvideBackend(fakeName, h.factory),
		broadcast.ProvideLocal(),
	}, opts...)...)
}

// configKeys returns every key t's fields decode from, as configvalidator names them, beneath prefix.
func configKeys(t reflect.Type, prefix string) []string {
	var keys []string

	for f := range t.Fields() {
		segment, ok := configvalidator.KeySegment(f)

		if !ok {
			continue
		}

		key := prefix

		if segment != "" {
			key = strings.TrimPrefix(prefix+"."+segment, ".")
		}

		if f.Type.Kind() == reflect.Struct && !configvalidator.DecodesText(f.Type) {
			keys = append(keys, configKeys(f.Type, key)...)

			continue
		}

		keys = append(keys, key)
	}

	return keys
}

// ignoring registers a subscriber on each of topics that does nothing, as a sending replica of the same service has
// the subscribers its peers do, so its app may broadcast on them.
func ignoring(topics ...string) fx.Option {
	opts := make([]fx.Option, 0, len(topics))

	for _, topic := range topics {
		opts = append(opts, broadcast.ProvideSubscriber[string](topic, func() func(context.Context, string) error {
			return func(context.Context, string) error { return nil }
		}))
	}

	return fx.Options(opts...)
}

// subscribing returns a hand-built Receiver on h with one subscriber, doing nothing, on each of topics, so a
// Broadcaster built over it may send on them.
func subscribing(t *testing.T, h *hub, topics ...string) *broadcast.Receiver {
	t.Helper()

	subs := make([]broadcast.Subscriber, 0, len(topics))

	for _, topic := range topics {
		subs = append(subs, broadcast.NewSubscriber(topic, func(context.Context, string) error { return nil }))
	}

	r, err := broadcast.NewReceiver(broadcast.Settings{}, broadcast.ReceiverParams{
		Backend:     broadcast.NamedBackend{Name: fakeName, Backend: h.backend()},
		Subscribers: subs,
	})
	require.NoError(t, err)

	return r
}

// receiving is on with the runner.
func receiving(h *hub, backend string, opts ...fx.Option) fx.Option {
	return on(h, backend, append([]fx.Option{broadcast.ProvideRunner()}, opts...)...)
}

// collector records what a subscriber was called with.
type collector[T any] struct {
	mu   sync.Mutex
	got  []T
	fail error
}

// subscribe registers c as a subscriber of topic.
func (c *collector[T]) subscribe(topic string, opts ...broadcast.SubscriberOption) fx.Option {
	return broadcast.ProvideSubscriber[T](topic, func() func(context.Context, T) error {
		return c.handle
	}, opts...)
}

// handle records v and returns the collector's failure.
func (c *collector[T]) handle(_ context.Context, v T) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.got = append(c.got, v)

	return c.fail
}

// setFail sets the failure the collector returns from now on.
func (c *collector[T]) setFail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.fail = err
}

// values returns what the subscriber was called with so far.
func (c *collector[T]) values() []T {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.got)
}

// waitFor waits until the collector holds n values and returns them.
func (c *collector[T]) waitFor(t *testing.T, n int) []T {
	t.Helper()

	require.Eventually(t, func() bool { return len(c.values()) >= n }, 5*time.Second, time.Millisecond)

	return c.values()
}

// meter is an in-memory meter provider and the reader its tests collect from.
type meter struct {
	provider *sdkmetric.MeterProvider
	reader   *sdkmetric.ManualReader
}

// newMeter returns a meter whose provider shuts down when the test ends.
func newMeter(t *testing.T) meter {
	t.Helper()

	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	t.Cleanup(func() { _ = provider.Shutdown(context.WithoutCancel(t.Context())) })

	return meter{provider: provider, reader: reader}
}

// sum returns the total of the counter name over data points carrying every attribute in attrs.
func (m meter) sum(t *testing.T, name string, attrs ...attribute.KeyValue) int64 {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, m.reader.Collect(t.Context(), &rm))

	var total int64

	for _, sm := range rm.ScopeMetrics {
		for _, met := range sm.Metrics {
			if met.Name != name {
				continue
			}

			data, ok := met.Data.(metricdata.Sum[int64])
			require.True(t, ok, "%s is not an int64 sum", name)

			for _, dp := range data.DataPoints {
				if hasAll(dp.Attributes, attrs) {
					total += dp.Value
				}
			}
		}
	}

	return total
}

// processed returns the number of subscriber calls recorded over data points carrying every attribute in attrs.
func (m meter) processed(t *testing.T, attrs ...attribute.KeyValue) uint64 {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, m.reader.Collect(t.Context(), &rm))

	var total uint64

	for _, sm := range rm.ScopeMetrics {
		for _, met := range sm.Metrics {
			if met.Name != "messaging.process.duration" {
				continue
			}

			data, ok := met.Data.(metricdata.Histogram[float64])
			require.True(t, ok, "messaging.process.duration is not a float64 histogram")

			for _, dp := range data.DataPoints {
				if hasAll(dp.Attributes, attrs) {
					total += dp.Count
				}
			}
		}
	}

	return total
}

// failures returns the number of subscriber calls on topic that failed.
func (m meter) failures(t *testing.T, topic string) uint64 {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, m.reader.Collect(t.Context(), &rm))

	var total uint64

	for _, sm := range rm.ScopeMetrics {
		for _, met := range sm.Metrics {
			data, ok := met.Data.(metricdata.Histogram[float64])

			if met.Name != "messaging.process.duration" || !ok {
				continue
			}

			for _, dp := range data.DataPoints {
				dest, _ := dp.Attributes.Value("messaging.destination.name")

				if _, failed := dp.Attributes.Value("error.type"); failed && dest.AsString() == topic {
					total += dp.Count
				}
			}
		}
	}

	return total
}

// invalidJSON returns the number of subscriber calls on topic that failed with error.type invalid_json.
func (m meter) invalidJSON(t *testing.T, topic string) uint64 {
	t.Helper()

	return m.processed(t,
		attribute.String("messaging.destination.name", topic),
		attribute.String("error.type", "invalid_json"),
	)
}

// option supplies the meter's provider to an app.
func (m meter) option() fx.Option {
	return fx.Supply(fx.Annotate(m.provider, fx.As(new(metric.MeterProvider))))
}

// hasAll reports whether set carries every attribute in attrs.
func hasAll(set attribute.Set, attrs []attribute.KeyValue) bool {
	for _, a := range attrs {
		if v, ok := set.Value(a.Key); !ok || v != a.Value {
			return false
		}
	}

	return true
}

// recorder is a slog.Handler that keeps every record.
type recorder struct {
	mu      sync.Mutex
	records []slog.Record
}

// Enabled reports true for every level.
func (*recorder) Enabled(context.Context, slog.Level) bool {
	return true
}

// Handle keeps rec.
func (r *recorder) Handle(_ context.Context, rec slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.records = append(r.records, rec)

	return nil
}

// WithAttrs returns r: tests read only messages and record attributes.
func (r *recorder) WithAttrs([]slog.Attr) slog.Handler {
	return r
}

// WithGroup returns r.
func (r *recorder) WithGroup(string) slog.Handler {
	return r
}

// failures returns the key attribute of every "broadcast subscriber failing" record.
func (r *recorder) failures(key string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	var values []string

	for _, rec := range r.records {
		if rec.Level != slog.LevelWarn || rec.Message != "broadcast subscriber failing" {
			continue
		}

		rec.Attrs(func(a slog.Attr) bool {
			if a.Key == key {
				values = append(values, a.Value.String())
			}

			return true
		})
	}

	return values
}

// warnings returns how many Warn records carry message.
func (r *recorder) warnings(message string) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	n := 0

	for _, rec := range r.records {
		if rec.Level == slog.LevelWarn && rec.Message == message {
			n++
		}
	}

	return n
}
