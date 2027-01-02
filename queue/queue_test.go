package queue_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"go.saifmahmud.name/pkg/queue"
)

func TestTwoAppsExchangeAMessage(t *testing.T) {
	t.Parallel()

	var m queue.Memory

	spansA, spansB := tracetest.NewSpanRecorder(), tracetest.NewSpanRecorder()
	metersA, metersB := newMeter(t), newMeter(t)
	got := make(chan order, 2)
	failed := false

	start(t, onMemory(&m, traced(spansB, metersB),
		queue.WithSettings(queue.Settings{RetryDelay: 10 * time.Millisecond}),
		handle("orders", func(_ context.Context, o order) error {
			if !failed {
				failed = true

				return errBroken
			}

			got <- o

			return nil
		})))

	a := start(t, onMemory(&m, traced(spansA, metersA), queue.DeclareQueue("main", "orders")))

	require.NoError(t, a.Sender.Send(t.Context(), "orders", order{ID: 42}))

	select {
	case o := <-got:
		assert.Equal(t, order{ID: 42}, o)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the handler wasn't called")
	}

	var producer sdktrace.ReadOnlySpan

	for _, s := range spansA.Ended() {
		if s.Name() == "send orders" {
			producer = s
		}
	}

	require.NotNil(t, producer)
	assert.Equal(t, trace.SpanKindProducer, producer.SpanKind())

	var consumers []sdktrace.ReadOnlySpan

	require.Eventually(t, func() bool {
		consumers = consumers[:0]

		for _, s := range spansB.Ended() {
			if s.Name() == "process orders" {
				consumers = append(consumers, s)
			}
		}

		return len(consumers) == 2
	}, 5*time.Second, time.Millisecond)

	for i, c := range consumers {
		assert.Equal(t, trace.SpanKindConsumer, c.SpanKind())
		assert.Equal(t, producer.SpanContext().TraceID(), c.Parent().TraceID())
		assert.Equal(t, producer.SpanContext().SpanID(), c.Parent().SpanID())
		assert.True(t, c.Parent().IsRemote(), "parented on the context the message carried")
		assert.Contains(t, c.Attributes(), attribute.Int("queue.attempt", i+1))
	}

	assert.Contains(t, consumers[0].Attributes(), attribute.String("queue.settlement", "retry"))
	assert.Contains(t, consumers[1].Attributes(), attribute.String("queue.settlement", "ack"))

	dest := attribute.String("messaging.destination.name", "orders")
	system := attribute.String("messaging.system", "queue.mem")

	assert.Equal(t, int64(1), metersA.sum(t, "messaging.client.sent.messages", dest, system))
	assert.Equal(t, int64(2), metersB.sum(t, "messaging.client.consumed.messages", dest, system))
	assert.Equal(t, uint64(2), metersB.processed(t, dest, system))
	assert.Equal(t, int64(1), metersB.sum(t, "queue.retried.messages", dest, system))
}
