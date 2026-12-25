package broadcast_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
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

func TestTwoAppsBroadcastToEachOther(t *testing.T) {
	t.Parallel()

	var a, b collector[key]

	h := &hub{}
	spansA, spansB := tracetest.NewSpanRecorder(), tracetest.NewSpanRecorder()
	metersA, metersB := newMeter(t), newMeter(t)
	ra := start(t, receiving(h, broadcast.Config{}, a.subscribe("cache.evict"), traced(spansA, metersA)))
	rb := start(t, receiving(h, broadcast.Config{}, b.subscribe("cache.evict"), traced(spansB, metersB)))

	require.NoError(t, ra.Sender.Broadcast(t.Context(), "cache.evict", key{Key: "from a"}))
	require.NoError(t, rb.Sender.Broadcast(t.Context(), "cache.evict", key{Key: "from b"}))

	assert.ElementsMatch(t, []key{{Key: "from a"}, {Key: "from b"}}, a.waitFor(t, 2))
	assert.ElementsMatch(t, []key{{Key: "from a"}, {Key: "from b"}}, b.waitFor(t, 2))

	var producer, consumer sdktrace.ReadOnlySpan

	for _, s := range spansA.Ended() {
		if s.Name() == "publish cache.evict" {
			producer = s
		}
	}

	require.Eventually(t, func() bool {
		for _, s := range spansB.Ended() {
			if s.Name() == "process cache.evict" && s.Parent().TraceID() == producer.SpanContext().TraceID() {
				consumer = s

				return true
			}
		}

		return false
	}, 5*time.Second, time.Millisecond)

	require.NotNil(t, producer)
	assert.Equal(t, trace.SpanKindProducer, producer.SpanKind())
	assert.Equal(t, trace.SpanKindConsumer, consumer.SpanKind())
	assert.Equal(t, producer.SpanContext().SpanID(), consumer.Parent().SpanID())
	assert.True(t, consumer.Parent().IsRemote(), "parented on the context the frame carried")

	topic := attribute.String("messaging.destination.name", "cache.evict")
	system := attribute.String("messaging.system", "broadcast.fake")

	assert.Equal(t, int64(1), metersA.sum(t, "messaging.client.sent.messages", topic, system))
	assert.Equal(t, int64(2), metersB.sum(t, "messaging.client.consumed.messages", topic, system),
		"its own local copy and a's message")
	require.Eventually(t, func() bool { return metersB.processed(t, topic, system) == 2 }, 5*time.Second,
		time.Millisecond, "each call is counted once its subscriber has returned")
}
