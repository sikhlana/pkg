package queue_test

import (
	"context"
	"testing"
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
	a := start(t, on(f, queue.Config{}, traced(spans, newMeter(t))))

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
	a := start(t, on(f, queue.Config{}))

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
	a := start(t, on(f, queue.Config{}))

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
	a := start(t, on(f, queue.Config{}, m.option()))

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

func TestSendEncodeFailure(t *testing.T) {
	t.Parallel()

	a := start(t, on(newFakeBackend(), queue.Config{}))

	require.ErrorIs(t, a.Sender.Send(t.Context(), "orders", make(chan int)), queue.ErrEncodeFailed)
}

func TestSendBeforeStartAndAfterStop(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	lc := fxtest.NewLifecycle(t)
	p, err := queue.NewProducer(queue.ProducerParams{Lifecycle: lc, Config: queue.Config{Mode: fakeMode}, Backend: f})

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
	p, err := queue.NewProducer(queue.ProducerParams{Lifecycle: lc, Config: queue.Config{Mode: fakeMode}, Backend: f})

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
	p, err := queue.NewProducer(queue.ProducerParams{Lifecycle: lc, Config: queue.Config{Mode: fakeMode}, Backend: b})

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
