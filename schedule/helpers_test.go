package schedule_test

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	// Zone data embedded in the test binary, so the tests don't depend on the host's.
	_ "time/tzdata"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/lock"
	"go.saifmahmud.name/pkg/schedule"
)

// tickLayout formats a recorded tick in its zone, so a test sees which side of a clock change it fell on.
const tickLayout = "Jan 2 15:04 MST"

// fakeSource is a Source listing the entries a test sets, recording its reads and the runs it's given.
type fakeSource struct {
	runs recorder

	mu      sync.Mutex
	entries []schedule.Entry
	err     error
	panic   any
	gate    chan struct{}
	run     func(ctx context.Context, key string) error
	reads   []time.Time

	// alternate reverses the entries on every other read, as a query without ORDER BY may.
	alternate bool
}

// newSource returns a source listing entries.
func newSource(entries ...schedule.Entry) *fakeSource {
	return &fakeSource{entries: entries}
}

// entry returns the entry key on cron, in its source's timezone.
func entry(key, cron string) schedule.Entry {
	return schedule.Entry{Key: key, Cron: cron}
}

// set makes the source list entries.
func (s *fakeSource) set(entries ...schedule.Entry) {
	s.mu.Lock()
	s.entries = entries
	s.mu.Unlock()
}

// fail makes reads fail with err, or succeed again with nil.
func (s *fakeSource) fail(err error) {
	s.mu.Lock()
	s.err = err
	s.mu.Unlock()
}

// panicWith makes reads panic with v, or stop panicking with nil.
func (s *fakeSource) panicWith(v any) {
	s.mu.Lock()
	s.panic = v
	s.mu.Unlock()
}

// alternateOrder makes every other read list the entries in reverse.
func (s *fakeSource) alternateOrder() {
	s.mu.Lock()
	s.alternate = true
	s.mu.Unlock()
}

// onRun makes each run call fn after it's recorded.
func (s *fakeSource) onRun(fn func(ctx context.Context, key string) error) {
	s.mu.Lock()
	s.run = fn
	s.mu.Unlock()
}

// block makes reads wait, once started, until the returned function is called, which the test's end calls at the
// latest.
func (s *fakeSource) block(t *testing.T) func() {
	t.Helper()

	gate := make(chan struct{})

	s.mu.Lock()
	s.gate = gate
	s.mu.Unlock()

	release := sync.OnceFunc(func() { close(gate) })

	t.Cleanup(release)

	return release
}

// readTimes returns when each read started, in UTC.
func (s *fakeSource) readTimes() []time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.reads)
}

// Entries records the read and returns the entries the test set, failing or panicking as it asked, once any block
// ends.
func (s *fakeSource) Entries(context.Context) ([]schedule.Entry, error) {
	s.mu.Lock()
	s.reads = append(s.reads, time.Now().UTC())
	entries, err, p, gate := slices.Clone(s.entries), s.err, s.panic, s.gate

	if s.alternate && len(s.reads)%2 == 0 {
		slices.Reverse(entries)
	}

	s.mu.Unlock()

	if gate != nil {
		<-gate
	}

	if p != nil {
		panic(p)
	}

	return entries, err
}

// Run records the run of key, then calls what onRun set.
func (s *fakeSource) Run(ctx context.Context, key string) error {
	s.runs.add(ctx, key)

	s.mu.Lock()
	run := s.run
	s.mu.Unlock()

	if run == nil {
		return nil
	}

	return run(ctx, key)
}

// source registers the source name, listed by src.
func source(name string, src schedule.Source, opts ...schedule.JobOption) fx.Option {
	return schedule.ProvideSource(name, func() schedule.Source { return src }, opts...)
}

// noop is a job that does nothing.
func noop(context.Context) error {
	return nil
}

// base returns the options of a test app: no fx logs, lock's Module over the local store, schedule's Module, and
// opts.
func base(opts ...fx.Option) fx.Option {
	return fx.Options(
		fx.NopLogger,
		lock.Module,
		lock.ProvideLocal(),
		fx.Supply(lock.Config{}),
		schedule.Module,
		fx.Supply(schedule.Config{}),
		fx.Options(opts...),
	)
}

// concurrency returns an option replacing a test app's schedule.Config with one capping runs at n.
func concurrency(n int) fx.Option {
	return fx.Decorate(func(schedule.Config) schedule.Config { return schedule.Config{Concurrency: n} })
}

// direct returns an option annotating j into JobGroup, as a Job given straight to the group.
func direct(j schedule.Job) fx.Option {
	return fx.Supply(fx.Annotate(j, fx.ResultTags(schedule.JobGroup)))
}

// provide registers the job name on cron, running fn.
func provide(name, cron string, fn func(ctx context.Context) error, opts ...schedule.JobOption) fx.Option {
	return schedule.ProvideJob(name, cron, func() func(context.Context) error { return fn }, opts...)
}

// startErr builds an app of base(opts...) that injects the Scheduler, then starts and stops it, returning the first
// error.
func startErr(t *testing.T, opts ...fx.Option) error {
	t.Helper()

	app := fx.New(base(opts...), fx.Invoke(func(*schedule.Scheduler) {}))

	if err := app.Err(); err != nil {
		return err
	}

	if err := app.Start(t.Context()); err != nil {
		return err
	}

	return app.Stop(t.Context())
}

// lockerOn returns a Locker over store, with a lifecycle of its own, started and stopped when the test ends.
func lockerOn(t *testing.T, store lock.Store) *lock.Locker {
	t.Helper()

	lc := fxtest.NewLifecycle(t)

	l, err := lock.New(lock.Params{Lifecycle: lc, Store: store})
	require.NoError(t, err)

	lc.RequireStart()
	t.Cleanup(lc.RequireStop)

	return l
}

// hookedStore is a lock store over a Local whose acquires of names starting waitAcquire wait for their context to end
// and fail with its error, as a store call the app's stop cuts off does; whose first acquire of a name starting
// stallFirst waits, ignoring its context, until stalled is closed, as a store stalled just after a claim landed does;
// whose acquires of names starting slowAcquire take slowFor, or until their context ends; whose acquires of names
// starting panicAcquire panic; and whose releases of names starting failRelease fail with errDown.
type hookedStore struct {
	lock.Local

	waitAcquire  string
	failRelease  string
	stallFirst   string
	stalled      chan struct{}
	stalling     atomic.Bool
	slowAcquire  string
	slowFor      time.Duration
	panicAcquire string
}

// Acquire acquires name as the Local does, once any wait or stall its name calls for is over.
func (s *hookedStore) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	if s.waitAcquire != "" && strings.HasPrefix(name, s.waitAcquire) {
		<-ctx.Done()

		return false, ctx.Err()
	}

	if s.stallFirst != "" && strings.HasPrefix(name, s.stallFirst) && s.stalling.CompareAndSwap(false, true) {
		<-s.stalled
	}

	if s.panicAcquire != "" && strings.HasPrefix(name, s.panicAcquire) {
		panic("store acquire panicked")
	}

	if s.slowAcquire != "" && strings.HasPrefix(name, s.slowAcquire) {
		t := time.NewTimer(s.slowFor)
		defer t.Stop()

		select {
		case <-t.C:
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}

	return s.Local.Acquire(ctx, name, owner, ttl)
}

// Release releases name as the Local does, unless it starts failRelease.
func (s *hookedStore) Release(ctx context.Context, name, owner string) (bool, error) {
	if s.failRelease != "" && strings.HasPrefix(name, s.failRelease) {
		return false, errDown
	}

	return s.Local.Release(ctx, name, owner)
}

// replica is a started test app standing for one of a service's replicas: schedule's Module and runner over a lock
// store it may share with other replicas. Its Scheduler's test seams can be set until its runner runs.
type replica struct {
	t         *testing.T
	Scheduler *schedule.Scheduler

	app     *fxtest.App
	runner  kernelrun.Func
	cancel  context.CancelFunc
	done    chan struct{}
	stopped bool
}

// runnersParams collects a test app's kernelrun runners.
type runnersParams struct {
	fx.In

	Runners []kernelrun.Runner `group:"kernelrun:runner"`
}

// newReplica builds and starts an app of schedule's Module, its runner and opts, over store, without running the
// runner, and stops it when the test ends.
func newReplica(t *testing.T, store lock.Store, opts ...fx.Option) *replica {
	t.Helper()

	r := &replica{t: t}

	var runners runnersParams

	r.app = fxtest.New(t,
		fx.NopLogger,
		lock.Module,
		lock.ProvideStore("shared", func() lock.Store { return store }),
		fx.Supply(lock.Config{}),
		schedule.Module,
		fx.Supply(schedule.Config{}),
		schedule.ProvideRunner(),
		fx.Options(opts...),
		fx.Populate(&r.Scheduler),
		fx.Invoke(func(p runnersParams) { runners = p }),
	)

	require.Len(t, runners.Runners, 1)
	assert.Equal(t, schedule.DefaultRunnerName, runners.Runners[0].Name)

	r.runner = runners.Runners[0].Func
	r.app.RequireStart()
	t.Cleanup(r.stop)

	return r
}

// start builds a replica, as newReplica does, and runs its runner.
func start(t *testing.T, store lock.Store, opts ...fx.Option) *replica {
	t.Helper()

	r := newReplica(t, store, opts...)

	r.run()

	return r
}

// run runs the replica's runner in the background.
func (r *replica) run() {
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.t.Context()))

	r.cancel = cancel
	r.done = make(chan struct{})

	go func() {
		defer close(r.done)

		assert.NoError(r.t, r.runner(ctx))
	}()
}

// stop ends the replica's runner and waits for it to return, as kernelrun does, then stops its app, once.
func (r *replica) stop() {
	if r.stopped {
		return
	}

	r.stopped = true

	if r.cancel != nil {
		r.cancel()
		<-r.done
	}

	r.app.RequireStop()
}

// hold makes s's loop wait, the first time its timer fires and before it handles the fired items, until the returned
// function is called, as if its replica were suspended. Later fires pass. The hold ends when the test does, at the
// latest.
func hold(t *testing.T, s *schedule.Scheduler) func() {
	t.Helper()

	var held atomic.Bool

	ch := make(chan struct{})

	schedule.SetBeforeFire(s, func() {
		if held.CompareAndSwap(false, true) {
			<-ch
		}
	})

	release := sync.OnceFunc(func() { close(ch) })

	t.Cleanup(release)

	return release
}

// sleepUntil sleeps until at. In a synctest bubble with nothing else running, it returns at once.
func sleepUntil(at time.Time) {
	time.Sleep(time.Until(at))
}

// utc returns the minute given in UTC, in 2027, the year of the clock changes the tests run through.
func utc(month time.Month, day, hour, minute int) time.Time {
	return time.Date(2027, month, day, hour, minute, 0, 0, time.UTC)
}

// record is one run a recorder saw: its tick, when it started, in UTC, and its entry's key.
type record struct {
	tick time.Time
	at   time.Time
	key  string
}

// recorder records the runs of the jobs it builds.
type recorder struct {
	mu   sync.Mutex
	runs []record
}

// job returns a job recording each run, then calling then when it isn't nil.
func (rec *recorder) job(then func(ctx context.Context) error) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		rec.add(ctx, "")

		if then == nil {
			return nil
		}

		return then(ctx)
	}
}

// add records a run of key under ctx.
func (rec *recorder) add(ctx context.Context, key string) {
	tick, _ := schedule.TickFrom(ctx)

	rec.mu.Lock()
	rec.runs = append(rec.runs, record{tick: tick, at: time.Now().UTC(), key: key})
	rec.mu.Unlock()
}

// records returns the runs recorded so far.
func (rec *recorder) records() []record {
	rec.mu.Lock()
	defer rec.mu.Unlock()

	return slices.Clone(rec.runs)
}

// ticks returns the ticks of the runs recorded so far, in tickLayout, in the order they ran.
func (rec *recorder) ticks() []string {
	var ticks []string

	for _, r := range rec.records() {
		ticks = append(ticks, r.tick.Format(tickLayout))
	}

	return ticks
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

// option supplies a text logger writing every level to l.
func (l *logs) option() fx.Option {
	return fx.Supply(slog.New(slog.NewTextHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug})))
}

// capture is a slog.Handler keeping every record, so a test can match a logged error with errors.Is.
type capture struct {
	mu      sync.Mutex
	records []slog.Record
}

// logged is a record capture kept: its level, string attributes and error.
type logged struct {
	level slog.Level
	attrs map[string]string
	err   error
}

// Enabled reports that every level is kept.
func (*capture) Enabled(context.Context, slog.Level) bool {
	return true
}

// Handle keeps r.
func (c *capture) Handle(_ context.Context, r slog.Record) error {
	c.mu.Lock()
	c.records = append(c.records, r.Clone())
	c.mu.Unlock()

	return nil
}

// WithAttrs returns c: the module logs no attributes on a logger of its own.
func (c *capture) WithAttrs([]slog.Attr) slog.Handler {
	return c
}

// WithGroup returns c: the module logs no groups.
func (c *capture) WithGroup(string) slog.Handler {
	return c
}

// option supplies a logger handled by c.
func (c *capture) option() fx.Option {
	return fx.Supply(slog.New(c))
}

// with returns the records logged with the message msg.
func (c *capture) with(msg string) []logged {
	c.mu.Lock()
	defer c.mu.Unlock()

	var out []logged

	for _, r := range c.records {
		if r.Message != msg {
			continue
		}

		l := logged{level: r.Level, attrs: map[string]string{}}

		r.Attrs(func(a slog.Attr) bool {
			if err, ok := a.Value.Any().(error); ok {
				l.err = err
			} else {
				l.attrs[a.Key] = a.Value.String()
			}

			return true
		})

		out = append(out, l)
	}

	return out
}

// telemetry records an app's spans and metrics in memory.
type telemetry struct {
	spans  *tracetest.SpanRecorder
	tracer *sdktrace.TracerProvider
	meter  *sdkmetric.MeterProvider
	reader *sdkmetric.ManualReader
}

// newTelemetry returns providers recording in memory, shut down when the test ends.
func newTelemetry(t *testing.T) telemetry {
	t.Helper()

	spans := tracetest.NewSpanRecorder()
	reader := sdkmetric.NewManualReader()
	tel := telemetry{
		spans:  spans,
		tracer: sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)),
		meter:  sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)),
		reader: reader,
	}

	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())

		assert.NoError(t, tel.tracer.Shutdown(ctx))
		assert.NoError(t, tel.meter.Shutdown(ctx))
	})

	return tel
}

// option supplies the providers to an app.
func (tel telemetry) option() fx.Option {
	return fx.Supply(
		fx.Annotate(tel.tracer, fx.As(new(trace.TracerProvider))),
		fx.Annotate(tel.meter, fx.As(new(metric.MeterProvider))),
	)
}

// skipped returns the latest schedule.entries.skipped of each source, by name, failing when a data point carries an
// entry key.
func (tel telemetry) skipped(t *testing.T) map[string]int64 {
	t.Helper()

	out := map[string]int64{}
	gauge, ok := tel.metrics(t)["schedule.entries.skipped"].(metricdata.Gauge[int64])

	if !ok {
		return out
	}

	for _, dp := range gauge.DataPoints {
		_, keyed := dp.Attributes.Value("schedule.key")

		assert.False(t, keyed, "schedule.entries.skipped carries no entry key")

		out[attr(dp.Attributes, "schedule.job")] = dp.Value
	}

	return out
}

// failures returns schedule.source.failures by source name.
func (tel telemetry) failures(t *testing.T) map[string]int64 {
	t.Helper()

	out := map[string]int64{}
	sum, ok := tel.metrics(t)["schedule.source.failures"].(metricdata.Sum[int64])

	if !ok {
		return out
	}

	for _, dp := range sum.DataPoints {
		out[attr(dp.Attributes, "schedule.job")] += dp.Value
	}

	return out
}

// runSpans returns the ended schedule.run spans, in the order they ended.
func (tel telemetry) runSpans() []sdktrace.ReadOnlySpan {
	var spans []sdktrace.ReadOnlySpan

	for _, s := range tel.spans.Ended() {
		if s.Name() == "schedule.run" {
			spans = append(spans, s)
		}
	}

	return spans
}

// metrics returns the metrics collected so far, by name.
func (tel telemetry) metrics(t *testing.T) map[string]metricdata.Aggregation {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, tel.reader.Collect(t.Context(), &rm))

	out := map[string]metricdata.Aggregation{}

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			out[m.Name] = m.Data
		}
	}

	return out
}

// runs returns schedule.runs by "<job>/<outcome>", failing when a data point carries an entry key.
func (tel telemetry) runs(t *testing.T) map[string]int64 {
	t.Helper()

	out := map[string]int64{}
	sum, ok := tel.metrics(t)["schedule.runs"].(metricdata.Sum[int64])

	if !ok {
		return out
	}

	for _, dp := range sum.DataPoints {
		_, keyed := dp.Attributes.Value("schedule.key")

		assert.False(t, keyed, "schedule.runs carries no entry key")

		out[attr(dp.Attributes, "schedule.job")+"/"+attr(dp.Attributes, "schedule.outcome")] += dp.Value
	}

	return out
}

// attr returns the string attribute key in set, or empty.
func attr(set attribute.Set, key attribute.Key) string {
	v, _ := set.Value(key)

	return v.AsString()
}

// spanAttr returns the string attribute key of span, or empty.
func spanAttr(span sdktrace.ReadOnlySpan, key attribute.Key) string {
	for _, kv := range span.Attributes() {
		if kv.Key == key {
			return kv.Value.AsString()
		}
	}

	return ""
}

// zone loads the IANA timezone name.
func zone(t *testing.T, name string) *time.Location {
	t.Helper()

	loc, err := time.LoadLocation(name)
	require.NoError(t, err)

	return loc
}

// setLocal makes the timezone name the process's local zone until the test ends. A test calling it can't run in
// parallel.
func setLocal(t *testing.T, name string) {
	t.Helper()

	loc := zone(t, name)
	old := time.Local

	time.Local = loc //nolint:reassign // The tests prove the host's zone never applies, even when an app changes it.

	t.Cleanup(func() {
		time.Local = old //nolint:reassign // Restores the zone setLocal changed.
	})
}
