package queue_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/queue"
)

// fakeName is the name tests register a fake backend under.
const fakeName = "fake"

// noBackends is the backend sections of an app whose backends take none.
type noBackends struct{}

// entry is a broker's entry in such an app.
type entry = queue.BrokerConfig[noBackends]

// provideConfig gives queue cfg, as an app's own constructor does.
func provideConfig[S any](cfg queue.Config[S]) fx.Option {
	return queue.ProvideConfig(func() queue.Config[S] { return cfg })
}

// named returns b as a Producer or a Worker built by hand takes it.
func named(b queue.Backend) queue.NamedBackend {
	return queue.NamedBackend{Name: fakeName, Backend: b}
}

// factoryOf returns a constructor, for queue.ProvideBackend, of a factory that gives every broker b.
func factoryOf(b queue.Backend) func() func(string, struct{}) queue.Backend {
	return func() func(string, struct{}) queue.Backend {
		return func(string, struct{}) queue.Backend { return b }
	}
}

// errBroken is the failure tests make a fake backend return.
var errBroken = errors.New("broken backend")

// fakeBackend is a backend tests drive: it records what's opened, sent and closed, and hands each receiver the
// deliveries a test pushes on its queue.
type fakeBackend struct {
	mu        sync.Mutex
	events    []string
	sent      []sentMessage
	opts      map[string]queue.ReceiveOptions
	queues    map[string]chan queue.Delivery
	openRecvs map[string]error

	sendErr       error
	openSenderErr error

	// closeNeedsLiveContext makes a receiver's Close fail on a context that has ended, as a broker's would.
	closeNeedsLiveContext bool

	// closeHangs makes a receiver's Close wait for its context to end, as a broker's does in an outage, and
	// sendCloseHangs the send half's.
	closeHangs     bool
	sendCloseHangs bool

	// deliveryLimit, when set, is how many deliveries the broker allows before it dead-letters a message natively, so
	// opening a queue whose maximum attempts are more fails with ErrPolicyUnsupported.
	deliveryLimit int

	// sendGate, when set, holds every Send until it's closed, and sending is closed once a Send waits on it.
	sendGate chan struct{}
	sending  chan struct{}

	// receiveFailures is how many Receive calls fail with errBroken before deliveries flow.
	receiveFailures atomic.Int32

	built atomic.Int32
}

// sentMessage is a message a fake backend's send half was given.
type sentMessage struct {
	name string
	msg  queue.Message
}

// fakeSender is a fakeBackend's send half.
type fakeSender struct {
	f *fakeBackend
}

// fakeReceiver is a fakeBackend's receiving half for one queue.
type fakeReceiver struct {
	f    *fakeBackend
	name string
}

// newFakeBackend returns a fake backend with no queues.
func newFakeBackend() *fakeBackend {
	return &fakeBackend{
		opts:      map[string]queue.ReceiveOptions{},
		queues:    map[string]chan queue.Delivery{},
		openRecvs: map[string]error{},
	}
}

// factory returns what builds a broker's backend on f, for queue.ProvideBackend, counting each time it does.
func (f *fakeBackend) factory() func(string, struct{}) queue.Backend {
	return func(string, struct{}) queue.Backend {
		f.built.Add(1)

		return f
	}
}

// record appends event to f's events.
func (f *fakeBackend) record(event string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.events = append(f.events, event)
}

// recorded returns f's events so far.
func (f *fakeBackend) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.events)
}

// sends returns what f's send half was given so far.
func (f *fakeBackend) sends() []sentMessage {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.sent)
}

// queue returns the channel the queue name's deliveries travel on.
func (f *fakeBackend) queue(name string) chan queue.Delivery {
	f.mu.Lock()
	defer f.mu.Unlock()

	ch := f.queues[name]

	if ch == nil {
		ch = make(chan queue.Delivery, 100)
		f.queues[name] = ch
	}

	return ch
}

// push hands d to a receiver of the queue name.
func (f *fakeBackend) push(name string, d queue.Delivery) {
	f.queue(name) <- d
}

// options returns the receive options the queue name was opened with.
func (f *fakeBackend) options(name string) queue.ReceiveOptions {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.opts[name]
}

// OpenSender opens the send half, or fails with openSenderErr.
func (f *fakeBackend) OpenSender(context.Context) (queue.SendCloser, error) {
	f.record("open-sender")

	if f.openSenderErr != nil {
		return nil, f.openSenderErr
	}

	return fakeSender{f: f}, nil
}

// OpenReceiver opens receiving for the queue name, or fails with the error set for it.
func (f *fakeBackend) OpenReceiver(_ context.Context, name string, opts queue.ReceiveOptions) (queue.Receiver, error) {
	f.record("open-receiver:" + name)

	f.mu.Lock()
	err := f.openRecvs[name]
	f.opts[name] = opts
	f.mu.Unlock()

	if err != nil {
		return nil, err
	}

	if f.deliveryLimit > 0 && opts.MaxAttempts > f.deliveryLimit {
		return nil, fmt.Errorf("%w: %d attempts beyond the broker's %d deliveries", queue.ErrPolicyUnsupported,
			opts.MaxAttempts, f.deliveryLimit)
	}

	return fakeReceiver{f: f, name: name}, nil
}

// Send records m, waiting on sendGate when it's set, and fails with sendErr.
func (s fakeSender) Send(ctx context.Context, name string, m queue.Message) error {
	if s.f.sendGate != nil {
		close(s.f.sending)

		select {
		case <-s.f.sendGate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	if s.f.sendErr != nil {
		return s.f.sendErr
	}

	s.f.mu.Lock()
	s.f.sent = append(s.f.sent, sentMessage{name: name, msg: m})
	s.f.mu.Unlock()

	return nil
}

// Close records the send half closing.
func (s fakeSender) Close(ctx context.Context) error {
	s.f.record("close-sender")

	if s.f.sendCloseHangs {
		<-ctx.Done()

		return ctx.Err()
	}

	return nil
}

// Receive returns the queue's next pushed delivery, after failing receiveFailures times.
func (r fakeReceiver) Receive(ctx context.Context) (queue.Delivery, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	if r.f.receiveFailures.Add(-1) >= 0 {
		return nil, errBroken
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case d := <-r.f.queue(r.name):
		return d, nil
	}
}

// Close records the receiving half closing.
func (r fakeReceiver) Close(ctx context.Context) error {
	r.f.record("close-receiver:" + r.name)

	if r.f.closeHangs {
		<-ctx.Done()
	}

	if r.f.closeHangs || r.f.closeNeedsLiveContext {
		return ctx.Err()
	}

	return nil
}

// settled is how a fake delivery was settled.
type settled struct {
	kind   string
	after  time.Duration
	reason string
}

// fakeDelivery is a delivery that records its settlement.
type fakeDelivery struct {
	msg       queue.Message
	attempt   int
	settleErr error
	settled   chan settled
}

// newDelivery returns a delivery of msg as attempt.
func newDelivery(msg queue.Message, attempt int) *fakeDelivery {
	return &fakeDelivery{msg: msg, attempt: attempt, settled: make(chan settled, 10)}
}

// Message returns the message.
func (d *fakeDelivery) Message() queue.Message {
	return d.msg
}

// Attempt returns the attempt.
func (d *fakeDelivery) Attempt() int {
	return d.attempt
}

// Ack records an acknowledgement.
func (d *fakeDelivery) Ack(context.Context) error {
	d.settled <- settled{kind: "ack"}

	return d.settleErr
}

// Retry records a retry.
func (d *fakeDelivery) Retry(_ context.Context, after time.Duration) error {
	d.settled <- settled{kind: "retry", after: after}

	return d.settleErr
}

// Release records a release.
func (d *fakeDelivery) Release(context.Context) error {
	d.settled <- settled{kind: "release"}

	return d.settleErr
}

// DeadLetter records a dead letter.
func (d *fakeDelivery) DeadLetter(_ context.Context, reason string) error {
	d.settled <- settled{kind: "dead_letter", reason: reason}

	return d.settleErr
}

// wait returns the delivery's settlement, failing the test when none comes.
func (d *fakeDelivery) wait(t *testing.T) settled {
	t.Helper()

	select {
	case s := <-d.settled:
		return s
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the delivery wasn't settled")

		return settled{}
	}
}

// unsettled checks the delivery isn't settled within d.
func (d *fakeDelivery) unsettled(t *testing.T, wait time.Duration) {
	t.Helper()

	select {
	case s := <-d.settled:
		require.FailNow(t, "the delivery was settled", "%+v", s)
	case <-time.After(wait):
	}
}

// leasedDelivery is a fake delivery whose broker locks it, renewing on the fake clock.
type leasedDelivery struct {
	*fakeDelivery

	clock    *fakeClock
	lock     time.Duration
	renewErr func(n int) error
	renewals atomic.Int32
	expiry   atomic.Int64
}

// newLeased returns a delivery of msg locked for lock on clock; renewErr gives the n-th renewal's error.
func newLeased(msg queue.Message, clock *fakeClock, lock time.Duration, renewErr func(n int) error) *leasedDelivery {
	d := &leasedDelivery{fakeDelivery: newDelivery(msg, 1), clock: clock, lock: lock, renewErr: renewErr}

	d.expiry.Store(clock.Now().Add(lock).UnixNano())

	return d
}

// Expiry returns when the lock lapses.
func (d *leasedDelivery) Expiry() time.Time {
	return time.Unix(0, d.expiry.Load())
}

// Renew extends the lock by its length from now, or fails as renewErr says.
func (d *leasedDelivery) Renew(context.Context) (time.Time, error) {
	n := int(d.renewals.Add(1))

	if d.renewErr != nil {
		if err := d.renewErr(n); err != nil {
			return time.Time{}, err
		}
	}

	next := d.clock.Now().Add(d.lock)

	d.expiry.Store(next.UnixNano())

	return next, nil
}

// fakeClock is a clock tests advance by hand.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	waiters []clockWaiter
}

// clockWaiter is a pending Until.
type clockWaiter struct {
	at time.Time
	ch chan time.Time
}

// newFakeClock returns a fake clock at the real time.
func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Now()}
}

// Now returns the clock's time.
func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

// Until returns a channel that receives the clock's time once it has reached at.
func (c *fakeClock) Until(at time.Time) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	ch := make(chan time.Time, 1)

	if !at.After(c.now) {
		ch <- c.now

		return ch
	}

	c.waiters = append(c.waiters, clockWaiter{at: at, ch: ch})

	return ch
}

// Advance moves the clock on by d, firing every Until now due.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = c.now.Add(d)

	c.waiters = slices.DeleteFunc(c.waiters, func(w clockWaiter) bool {
		if w.at.After(c.now) {
			return false
		}

		w.ch <- c.now

		return true
	})
}

// waitForWaiter waits until an Until is pending.
func (c *fakeClock) waitForWaiter(t *testing.T) {
	t.Helper()

	require.Eventually(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()

		return len(c.waiters) > 0
	}, 5*time.Second, time.Millisecond)
}

// waitForWaitersAt waits until n Untils for at are pending.
func (c *fakeClock) waitForWaitersAt(t *testing.T, at time.Time, n int) {
	t.Helper()

	require.Eventually(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()

		count := 0

		for _, w := range c.waiters {
			if w.at.Equal(at) {
				count++
			}
		}

		return count >= n
	}, 5*time.Second, time.Millisecond)
}

// app is a started test app's queue values: its brokers, and the sender and the worker of main.
type app struct {
	Brokers *queue.Brokers
	Sender  queue.Sender
	Worker  *queue.Worker

	fxApp   *fxtest.App
	runners []kernelrun.Runner
	base    context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	stopped atomic.Bool
}

// runnersParams collects a test app's kernelrun runners.
type runnersParams struct {
	fx.In

	Runners []kernelrun.Runner `group:"kernelrun:runner"`
}

// build builds and starts an app of opts that sends to main and holds its worker, under fxtest, without running its
// runners, and stops it when the test ends.
func build(t *testing.T, opts ...fx.Option) *app {
	t.Helper()

	var (
		sender queue.Sender
		worker *queue.Worker
	)

	a := launch(t, fx.Options(opts...), sending("main", &sender), holding("main", &worker))
	a.Sender, a.Worker = sender, worker

	return a
}

// launch builds and starts an app of opts, which uses no broker but those opts do, under fxtest, without running its
// runners, and stops it when the test ends.
func launch(t *testing.T, opts ...fx.Option) *app {
	t.Helper()

	a := &app{base: context.WithoutCancel(t.Context()), cancel: func() {}}
	a.fxApp = fxtest.New(t,
		fx.NopLogger,
		fx.Options(opts...),
		fx.Populate(&a.Brokers),
		fx.Invoke(func(p runnersParams) { a.runners = p.Runners }),
	)

	a.fxApp.RequireStart()
	t.Cleanup(a.stop)

	return a
}

// sending asks for the sender of broker as the app is built, and puts it in s.
func sending(broker string, s *queue.Sender) fx.Option {
	return fx.Invoke(func(b *queue.Brokers) error {
		var err error

		*s, err = b.Sender(broker)

		return err
	})
}

// holding asks for the worker of broker as the app is built, and puts it in w.
func holding(broker string, w **queue.Worker) fx.Option {
	return fx.Invoke(fx.Annotate(func(held *queue.Worker) { *w = held }, fx.ParamTags(queue.WorkerNameTag(broker))))
}

// inGroup provides h's result straight into the handler group.
func inGroup(constructor any) fx.Option {
	return fx.Provide(fx.Annotate(constructor, fx.ResultTags(queue.HandlerGroup)))
}

// run runs the app's runners in the background.
func (a *app) run() {
	ctx, cancel := context.WithCancel(a.base)

	a.cancel = cancel

	for _, rn := range a.runners {
		a.wg.Go(func() { _ = rn.Func(ctx) })
	}
}

// stopRunning ends the app's runners and waits for them, as kernelrun does before the app stops.
func (a *app) stopRunning() {
	a.cancel()
	a.wg.Wait()
}

// stop ends the app's runners and stops it, once.
func (a *app) stop() {
	if a.stopped.Swap(true) {
		return
	}

	a.stopRunning()
	a.fxApp.RequireStop()
}

// start builds and starts an app of opts, runs its runners and, when it has one, waits for its worker to serve.
func start(t *testing.T, opts ...fx.Option) *app {
	t.Helper()

	a := build(t, opts...)

	a.run()

	if len(a.runners) > 0 {
		check := a.Worker.Check()

		require.Eventually(t, func() bool { return check(t.Context()) == nil }, 5*time.Second, time.Millisecond)
	}

	return a
}

// buildErr builds an app of opts that sends to main, and starts it, returning the first error.
func buildErr(t *testing.T, opts ...fx.Option) error {
	t.Helper()

	app := fx.New(
		fx.NopLogger,
		fx.Options(opts...),
		fx.Invoke(func(b *queue.Brokers, _ runnersParams) error {
			_, err := b.Sender("main")

			return err
		}),
	)

	if err := app.Err(); err != nil {
		return err
	}

	if err := app.Start(t.Context()); err != nil {
		return err
	}

	return app.Stop(t.Context())
}

// unusedErr returns what an app of opts, which neither sends nor receives, fails with as it's built, or nil.
func unusedErr(opts ...fx.Option) error {
	return fx.New(fx.NopLogger, fx.Options(opts...)).Err()
}

// on returns the options of an app whose broker main is on f: the Module, main with the entry cfg, and f's backend, the
// only one unless opts register more.
func on(f *fakeBackend, cfg entry, opts ...fx.Option) fx.Option {
	return fx.Options(append([]fx.Option{
		queue.Module,
		queue.ProvideBroker("main"),
		provideConfig(queue.Config[noBackends]{"main": cfg}),
		queue.ProvideBackend(fakeName, f.factory),
	}, opts...)...)
}

// receiving is on with main's runner.
func receiving(f *fakeBackend, cfg entry, opts ...fx.Option) fx.Option {
	return on(f, cfg, append([]fx.Option{queue.ProvideRunner("main")}, opts...)...)
}

// handle registers fn as the handler of the queue name on main.
func handle[T any](name string, fn func(context.Context, T) error, opts ...queue.HandlerOption) fx.Option {
	return handleOn("main", name, fn, opts...)
}

// handleOn registers fn as the handler of the queue name on broker.
func handleOn[T any](
	broker, name string,
	fn func(context.Context, T) error,
	opts ...queue.HandlerOption,
) fx.Option {
	return queue.ProvideHandler[T](broker, name, func() func(context.Context, T) error { return fn }, opts...)
}

// jsonMessage returns a message carrying v as JSON, with id.
func jsonMessage(t *testing.T, id string, v any) queue.Message {
	t.Helper()

	body, err := json.Marshal(v)

	require.NoError(t, err)

	return queue.Message{ID: id, ContentType: "application/json", Metadata: map[string]string{}, Body: body}
}

// categorized is an error faults classifies as its category.
type categorized struct {
	category faults.Category
}

// Error names the category.
func (e *categorized) Error() string {
	return fmt.Sprintf("%s failure", e.category)
}

// Category returns the error's category.
func (e *categorized) Category() faults.Category {
	return e.category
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

// processed returns the number of attempts recorded over data points carrying every attribute in attrs.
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

// recorder is a slog.Handler that keeps every record, with the attributes its logger carries.
type recorder struct {
	mu      sync.Mutex
	records []slog.Record
}

// attributed is a recorder's handler of a logger that carries attrs.
type attributed struct {
	*recorder

	attrs []slog.Attr
}

// Handle keeps rec, with h's attributes.
func (h attributed) Handle(ctx context.Context, rec slog.Record) error {
	rec = rec.Clone()
	rec.AddAttrs(h.attrs...)

	return h.recorder.Handle(ctx, rec)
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

// WithAttrs returns a handler that keeps records in r, with attrs.
func (r *recorder) WithAttrs(attrs []slog.Attr) slog.Handler {
	return attributed{recorder: r, attrs: attrs}
}

// WithGroup returns r.
func (r *recorder) WithGroup(string) slog.Handler {
	return r
}

// option supplies a logger writing to r to an app.
func (r *recorder) option() fx.Option {
	return fx.Supply(slog.New(r))
}

// count returns how many records carry message.
func (r *recorder) count(message string) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	n := 0

	for _, rec := range r.records {
		if rec.Message == message {
			n++
		}
	}

	return n
}

// countOn returns how many records carry message and say broker is the one they're about.
func (r *recorder) countOn(broker, message string) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	n := 0

	for _, rec := range r.records {
		rec.Attrs(func(a slog.Attr) bool {
			if rec.Message == message && a.Key == "broker" && a.Value.String() == broker {
				n++
			}

			return true
		})
	}

	return n
}

// attr returns the value of key on the first record carrying message, and false when there's none.
func (r *recorder) attr(message, key string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, rec := range r.records {
		if rec.Message != message {
			continue
		}

		var (
			value string
			found bool
		)

		rec.Attrs(func(a slog.Attr) bool {
			if a.Key == key {
				value, found = a.Value.String(), true

				return false
			}

			return true
		})

		return value, found
	}

	return "", false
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
