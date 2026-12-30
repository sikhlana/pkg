package queue_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/typepb"

	"go.saifmahmud.name/pkg/queue"
)

// traced supplies an app with a tracer provider recording into spans, the W3C trace context propagator and m's meter
// provider.
func traced(spans *tracetest.SpanRecorder, m meter) fx.Option {
	return fx.Options(
		fx.Supply(
			fx.Annotate(
				sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)),
				fx.As(new(trace.TracerProvider)),
			),
			fx.Annotate(propagation.TraceContext{}, fx.As(new(propagation.TextMapPropagator))),
		),
		m.option(),
	)
}

func TestSendCarriesIDContentTypeAndTraceContext(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	spans := tracetest.NewSpanRecorder()
	a := start(t, on(f, queue.Config{}, traced(spans, newMeter(t)), queue.DeclareQueue("orders")))

	require.NoError(t, a.Sender.Send(t.Context(), "orders", order{ID: 42}))

	sent := f.sends()

	require.Len(t, sent, 1)
	assert.Equal(t, "orders", sent[0].name)

	id, err := uuid.Parse(sent[0].msg.ID)

	require.NoError(t, err)
	assert.Equal(t, uuid.Version(7), id.Version())
	assert.Equal(t, "application/json; charset=utf-8", sent[0].msg.ContentType)
	assert.JSONEq(t, `{"id":42}`, string(sent[0].msg.Body))
	assert.NotEmpty(t, sent[0].msg.Metadata["traceparent"])

	ended := spans.Ended()

	require.Len(t, ended, 1)
	assert.Equal(t, "send orders", ended[0].Name())
	assert.Equal(t, trace.SpanKindProducer, ended[0].SpanKind())
	assert.Contains(t, sent[0].msg.Metadata["traceparent"], ended[0].SpanContext().SpanID().String())
}

func TestSendAProtoMessageAsBinary(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	a := start(t, on(f, queue.Config{}, queue.DeclareQueue("orders")))

	require.NoError(t, a.Sender.Send(t.Context(), "orders", &typepb.Type{Name: "orders"}))

	sent := f.sends()

	require.Len(t, sent, 1)
	assert.Equal(t, "application/x-protobuf", sent[0].msg.ContentType)

	var got typepb.Type

	require.NoError(t, proto.Unmarshal(sent[0].msg.Body, &got))
	assert.Equal(t, "orders", got.GetName())
}

func TestSendWithID(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	a := start(t, on(f, queue.Config{}, queue.DeclareQueue("orders")))

	require.NoError(t, a.Sender.Send(t.Context(), "orders", order{ID: 42}, queue.WithID("order-42"), nil))

	sent := f.sends()

	require.Len(t, sent, 1)
	assert.Equal(t, "order-42", sent[0].msg.ID)
}

func TestSendBackendErrorIsReturnedAndCounted(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	f.sendErr = errBroken
	m := newMeter(t)
	a := start(t, on(f, queue.Config{}, m.option(), queue.DeclareQueue("orders")))

	err := a.Sender.Send(t.Context(), "orders", order{ID: 42})

	require.ErrorIs(t, err, errBroken)
	assert.Equal(t, "sending: broken backend", err.Error())
	assert.Equal(t, int64(1), m.sum(t, "messaging.client.sent.messages",
		attribute.String("messaging.destination.name", "orders"),
		attribute.String("messaging.system", "queue.fake"),
		attribute.String("error.type", "*errors.errorString"),
	))
}

func TestSendInvalidQueue(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	m := newMeter(t)
	spans := tracetest.NewSpanRecorder()
	a := start(t, on(f, queue.Config{}, traced(spans, m)))

	for _, name := range []string{"orders/eu", "", "a b"} {
		require.ErrorIs(t, a.Sender.Send(t.Context(), name, order{}), queue.ErrInvalidQueue)
	}

	assert.Empty(t, f.sends())
	assert.Equal(t, int64(3), m.sum(t, "messaging.client.sent.messages",
		attribute.String("messaging.destination.name", "invalid"),
		attribute.String("error.type", "invalid_queue")), "every failed send is counted under a fixed destination")

	ended := spans.Ended()

	require.Len(t, ended, 3)

	for _, s := range ended {
		assert.Equal(t, "send invalid", s.Name())
	}
}

func TestSendUndeclaredQueue(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	m := newMeter(t)
	a := start(t, on(f, queue.Config{}, m.option(),
		handle("orders", func(context.Context, order) error { return nil })))

	err := a.Sender.Send(t.Context(), "invoices", order{})

	require.ErrorIs(t, err, queue.ErrUndeclared)
	assert.Contains(t, err.Error(), `"invoices"`)
	assert.Contains(t, err.Error(), "declared: orders")
	assert.Empty(t, f.sends(), "the backend isn't called")
	assert.Equal(t, int64(1), m.sum(t, "messaging.client.sent.messages",
		attribute.String("messaging.destination.name", "invalid"),
		attribute.String("error.type", "undeclared")), "counted under a fixed destination")
	require.ErrorIs(t, a.Sender.Send(t.Context(), "Invoices", order{}), queue.ErrInvalidQueue,
		"a malformed name is refused before an undeclared one")
}

func TestSendWithNothingDeclared(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	a := start(t, on(f, queue.Config{}))

	err := a.Sender.Send(t.Context(), "emails", order{})

	require.ErrorIs(t, err, queue.ErrUndeclared)
	require.ErrorContains(t, err, `queue "emails", none declared`)
	assert.Empty(t, f.sends(), "the backend isn't called")
}

func TestSendDeclaredQueues(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	a := start(t, on(f, queue.Config{},
		queue.DeclareQueue("invoices"),
		queue.DeclareQueue("invoices"),
		handle("orders", func(context.Context, order) error { return nil })))

	require.NoError(t, a.Sender.Send(t.Context(), "invoices", order{ID: 1}), "a queue declared for sending")
	require.NoError(
		t,
		a.Sender.Send(t.Context(), "orders", order{ID: 2}),
		"a queue with a handler needs no declaration",
	)

	sent := f.sends()

	require.Len(t, sent, 2)
	assert.Equal(t, "invoices", sent[0].name)
	assert.Equal(t, "orders", sent[1].name)
}

func TestDeclareQueueInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"Invoices", "billing.invoices", ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			require.ErrorIs(t, buildErr(t, on(newFakeBackend(), queue.Config{}, queue.DeclareQueue(name))),
				queue.ErrInvalidQueue)
		})
	}
}

func TestSendEncodeFailure(t *testing.T) {
	t.Parallel()

	a := start(t, on(newFakeBackend(), queue.Config{}, queue.DeclareQueue("orders")))

	require.ErrorIs(t, a.Sender.Send(t.Context(), "orders", make(chan int)), queue.ErrEncodeFailed)
}

func TestSendBeforeStartAndAfterStop(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	lc := fxtest.NewLifecycle(t)
	p, err := queue.NewProducer(queue.ProducerParams{
		Lifecycle: lc,
		Config:    queue.Config{Mode: fakeMode},
		Backend:   f,
		Queues:    []string{"orders"},
	})

	require.NoError(t, err)
	require.ErrorIs(t, p.Send(t.Context(), "orders", order{}), queue.ErrNotStarted)

	lc.RequireStart()

	require.NoError(t, p.Send(t.Context(), "orders", order{}))

	lc.RequireStop()

	require.ErrorIs(t, p.Send(t.Context(), "orders", order{}), queue.ErrNotStarted)
	assert.Equal(t, []string{"open-sender", "close-sender"}, f.recorded())
}

func TestOpenSenderFailureFailsStartup(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	f.openSenderErr = errBroken

	require.ErrorIs(t, buildErr(t, on(f, queue.Config{})), errBroken)
}

func TestCloseWaitsForSendsInFlight(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	f.sendGate, f.sending = make(chan struct{}), make(chan struct{})
	lc := fxtest.NewLifecycle(t)
	p, err := queue.NewProducer(queue.ProducerParams{
		Lifecycle: lc,
		Config:    queue.Config{Mode: fakeMode},
		Backend:   f,
		Queues:    []string{"orders"},
	})

	require.NoError(t, err)

	lc.RequireStart()

	sent := make(chan error, 1)

	go func() { sent <- p.Send(t.Context(), "orders", order{ID: 1}) }()

	<-f.sending

	stopped := make(chan struct{})

	go func() {
		lc.RequireStop()
		close(stopped)
	}()

	select {
	case <-stopped:
		require.FailNow(t, "stopping returned with a send in flight")
	case <-time.After(50 * time.Millisecond):
	}

	close(f.sendGate)

	require.NoError(t, <-sent)
	<-stopped
	assert.Equal(t, []string{"open-sender", "close-sender"}, f.recorded())
	assert.Len(t, f.sends(), 1)
}

func TestSenderAndProducerAreOne(t *testing.T) {
	t.Parallel()

	a := start(t, on(newFakeBackend(), queue.Config{}))

	assert.Same(t, a.Producer, a.Sender)
}

// blockingSender is a backend whose send half blocks every Send until its context ends.
type blockingSender struct {
	sending chan struct{}
	ended   chan error
}

// OpenSender returns the send half.
func (b *blockingSender) OpenSender(context.Context) (queue.SendCloser, error) {
	return b, nil
}

// OpenReceiver isn't used.
func (*blockingSender) OpenReceiver(context.Context, string, queue.ReceiveOptions) (queue.Receiver, error) {
	return nil, errBroken
}

// Send signals it's under way and waits for ctx to end.
func (b *blockingSender) Send(ctx context.Context, _ string, _ queue.Message) error {
	close(b.sending)
	<-ctx.Done()

	b.ended <- ctx.Err()

	return ctx.Err()
}

// Close does nothing.
func (*blockingSender) Close(context.Context) error {
	return nil
}

func TestCloseGivesUpOnASendBlockedOnTheBroker(t *testing.T) {
	t.Parallel()

	b := &blockingSender{sending: make(chan struct{}), ended: make(chan error, 1)}
	lc := fxtest.NewLifecycle(t)
	p, err := queue.NewProducer(queue.ProducerParams{
		Lifecycle: lc,
		Config:    queue.Config{Mode: fakeMode},
		Backend:   b,
		Queues:    []string{"orders"},
	})

	require.NoError(t, err)

	lc.RequireStart()

	sent := make(chan error, 1)

	go func() { sent <- p.Send(context.WithoutCancel(t.Context()), "orders", order{ID: 1}) }()

	<-b.sending

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	began := time.Now()

	require.NoError(t, lc.Stop(ctx))
	assert.Less(t, time.Since(began), 2*time.Second, "close returned by its context")
	require.ErrorIs(t, <-b.ended, context.Canceled, "the blocked send's context was cancelled")
	require.ErrorIs(t, <-sent, context.Canceled)
	require.ErrorIs(t, p.Send(t.Context(), "orders", order{}), queue.ErrNotStarted)
}

// outage is a backend that holds a Send as amqpqueue does while the broker is down, until its context ends, or for
// good when stuck is set. It records how its send half is closed, and closing it waits for its context to end when slow
// is set.
type outage struct {
	stuck   chan struct{}
	slow    bool
	sending chan struct{}

	cutOff   time.Time
	closedOn error
	closedBy time.Time
}

// OpenSender returns the send half.
func (o *outage) OpenSender(context.Context) (queue.SendCloser, error) {
	return o, nil
}

// OpenReceiver isn't used.
func (*outage) OpenReceiver(context.Context, string, queue.ReceiveOptions) (queue.Receiver, error) {
	return nil, errBroken
}

// Send signals it's under way, waits for ctx to end and records when it did.
func (o *outage) Send(ctx context.Context, _ string, _ queue.Message) error {
	close(o.sending)
	<-ctx.Done()

	o.cutOff = time.Now()

	if o.stuck != nil {
		<-o.stuck
	}

	return ctx.Err()
}

// Close records the state of ctx and its deadline.
func (o *outage) Close(ctx context.Context) error {
	o.closedOn = ctx.Err()
	o.closedBy, _ = ctx.Deadline()

	if o.slow {
		<-ctx.Done()
	}

	return nil
}

func TestClosingAnIdleSendHalfIsBounded(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		b := &outage{slow: true}
		lc := fxtest.NewLifecycle(t)
		_, err := queue.NewProducer(queue.ProducerParams{
			Lifecycle: lc,
			Config:    queue.Config{Mode: fakeMode},
			Backend:   b,
			Queues:    []string{"orders"},
		})
		require.NoError(t, err)

		lc.RequireStart()

		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()

		began := time.Now()

		require.NoError(t, lc.Stop(ctx))
		assert.Equal(t, 5*time.Second, time.Since(began), "a broker that doesn't answer leaves most of the stop")
	})
}

func TestCloseLeavesLaterStopHooksTime(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		stopTimeout time.Duration
		sendTimeout time.Duration
		stuck, slow bool

		// wantCutOff is how long before the stop deadline the send's context ends.
		wantCutOff time.Duration
	}{
		"a send with no deadline":           {stopTimeout: 15 * time.Second, wantCutOff: time.Second},
		"a send whose deadline comes later": {stopTimeout: 15 * time.Second, sendTimeout: time.Minute, wantCutOff: time.Second},
		"a send whose deadline comes first": {
			stopTimeout: 15 * time.Second, sendTimeout: 5 * time.Second, wantCutOff: 10 * time.Second,
		},
		"what a worker leaves of the stop": {stopTimeout: 500 * time.Millisecond, wantCutOff: 250 * time.Millisecond},
		"a send that ignores its context":  {stopTimeout: 15 * time.Second, stuck: true, wantCutOff: time.Second},
		"a send half slow to close":        {stopTimeout: 15 * time.Second, slow: true, wantCutOff: time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				b := &outage{slow: tt.slow, sending: make(chan struct{})}

				if tt.stuck {
					b.stuck = make(chan struct{})
					defer close(b.stuck)
				}

				var p *queue.Producer

				flushed := errBroken
				app := fx.New(
					fx.NopLogger,
					// Registered before the Producer's hook, so it stops after it, as a telemetry flush or a pool does.
					fx.Invoke(func(lc fx.Lifecycle) {
						lc.Append(fx.StopHook(func(ctx context.Context) { flushed = ctx.Err() }))
					}),
					queue.Module,
					fx.Supply(queue.Config{}),
					queue.ProvideBackend(fakeMode, func() queue.Backend { return b }),
					queue.DeclareQueue("orders"),
					fx.Populate(&p),
				)
				require.NoError(t, app.Err())
				require.NoError(t, app.Start(t.Context()))

				ctx := context.WithoutCancel(t.Context())

				if tt.sendTimeout > 0 {
					var cancel context.CancelFunc

					ctx, cancel = context.WithTimeout(ctx, tt.sendTimeout)
					defer cancel()
				}

				go func() { _ = p.Send(ctx, "orders", order{ID: 1}) }()

				<-b.sending

				stopCtx, cancel := context.WithTimeout(t.Context(), tt.stopTimeout)
				defer cancel()

				deadline, _ := stopCtx.Deadline()

				require.NoError(t, app.Stop(stopCtx))
				synctest.Wait()

				assert.Equal(
					t,
					tt.wantCutOff,
					deadline.Sub(b.cutOff),
					"how long before the deadline the send is cut off",
				)
				require.NoError(t, b.closedOn, "the send half is closed on a live context")
				assert.True(t, b.closedBy.Before(deadline), "closing the send half can't use up the stop")
				require.NoError(t, flushed, "the hook registered before the Producer runs, on a live context")
			})
		})
	}
}
