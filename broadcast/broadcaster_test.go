package broadcast_test

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/broadcast"
)

// newBroadcaster returns a started Broadcaster on h, traced into spans, over a receiver that subscribes to cache.evict
// and never serves.
func newBroadcaster(t *testing.T, h *hub, spans *tracetest.SpanRecorder) *broadcast.Broadcaster {
	t.Helper()

	lc := fxtest.NewLifecycle(t)
	b, err := broadcast.NewBroadcaster(broadcast.BroadcasterParams{
		Lifecycle:      lc,
		Config:         broadcast.Config{Mode: fakeMode},
		Backend:        h.backend(),
		Receiver:       subscribing(t, h, "cache.evict"),
		TracerProvider: sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)),
		Propagator:     propagation.TraceContext{},
	})
	require.NoError(t, err)

	lc.RequireStart()
	t.Cleanup(lc.RequireStop)

	return b
}

func TestBroadcastFrame(t *testing.T) {
	t.Parallel()

	h, spans := &hub{}, tracetest.NewSpanRecorder()
	b := newBroadcaster(t, h, spans)
	other := newBroadcaster(t, h, tracetest.NewSpanRecorder())

	require.NoError(t, b.Broadcast(t.Context(), "cache.evict", key{Key: "a"}))
	require.NoError(t, b.Broadcast(t.Context(), "cache.evict", key{Key: "b"}))
	require.NoError(t, other.Broadcast(t.Context(), "cache.evict", key{Key: "c"}))

	frames := h.published(t)

	require.Len(t, frames, 3)
	assert.Equal(t, "cache.evict", frames[0].GetTopic())
	assert.Equal(t, "application/json; charset=utf-8", frames[0].GetContentType())
	assert.JSONEq(t, `{"key":"a"}`, string(frames[0].GetBody()))
	assert.NotEmpty(t, frames[0].GetOrigin())
	assert.Equal(t, frames[0].GetOrigin(), frames[1].GetOrigin(), "one origin per process")
	assert.NotEqual(t, frames[0].GetOrigin(), frames[2].GetOrigin(), "another broadcaster's origin")

	ended := spans.Ended()

	require.Len(t, ended, 2)
	assert.Equal(t, "publish cache.evict", ended[0].Name())
	assert.Contains(t, frames[0].GetMetadata()["traceparent"], ended[0].SpanContext().TraceID().String())
}

func TestBackendErrorReturnsAndMakesNoLocalCopy(t *testing.T) {
	t.Parallel()

	var got collector[string]

	r := start(t, receiving(&hub{publishErr: errBroken}, broadcast.Config{}, got.subscribe("cache.evict")))

	require.ErrorIs(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"), errBroken)
	assert.Empty(t, got.values())
}

func TestBroadcastOnAnInvalidTopic(t *testing.T) {
	t.Parallel()

	b := newBroadcaster(t, &hub{}, tracetest.NewSpanRecorder())

	for _, topic := range []string{"cache:evict", "", "cache evict"} {
		err := b.Broadcast(t.Context(), topic, "a")

		require.ErrorIs(t, err, broadcast.ErrInvalidTopic, topic)
		assert.Contains(t, err.Error(), `"`+topic+`"`)
	}
}

func TestBroadcastOnAReservedTopic(t *testing.T) {
	t.Parallel()

	b := newBroadcaster(t, &hub{}, tracetest.NewSpanRecorder())

	for _, topic := range []string{broadcast.HeartbeatTopic, "broadcast.other"} {
		err := b.Broadcast(t.Context(), topic, "a")

		require.ErrorIs(t, err, broadcast.ErrReservedTopic, topic)
		assert.Contains(t, err.Error(), `"`+topic+`"`)
	}
}

func TestBroadcastBeforeStart(t *testing.T) {
	t.Parallel()

	h := &hub{}
	b, err := broadcast.NewBroadcaster(broadcast.BroadcasterParams{
		Lifecycle: fxtest.NewLifecycle(t),
		Config:    broadcast.Config{Mode: fakeMode},
		Backend:   h.backend(),
		Receiver:  subscribing(t, h, "cache.evict"),
	})
	require.NoError(t, err)

	require.ErrorIs(t, b.Broadcast(t.Context(), "cache.evict", "a"), broadcast.ErrNotStarted)
}

func TestBroadcastAndCloseOverlap(t *testing.T) {
	t.Parallel()

	h := &hub{}
	lc := fxtest.NewLifecycle(t)
	b, err := broadcast.NewBroadcaster(broadcast.BroadcasterParams{
		Lifecycle: lc,
		Config:    broadcast.Config{Mode: fakeMode},
		Backend:   h.backend(),
		Receiver:  subscribing(t, h, "cache.evict"),
	})
	require.NoError(t, err)

	lc.RequireStart()

	var (
		wg       sync.WaitGroup
		failures atomic.Int32
	)

	for range 8 {
		wg.Go(func() {
			for {
				sendErr := b.Broadcast(t.Context(), "cache.evict", "a")

				if errors.Is(sendErr, broadcast.ErrNotStarted) {
					return
				}

				if sendErr != nil {
					failures.Add(1)
				}
			}
		})
	}

	time.Sleep(10 * time.Millisecond)
	lc.RequireStop()
	wg.Wait()

	assert.Zero(t, failures.Load())
	assert.Zero(t, h.publishAfterClose.Load(), "no publish ran on the closed publisher")
	require.ErrorIs(t, b.Broadcast(t.Context(), "cache.evict", "a"), broadcast.ErrNotStarted)
}

func TestEncodeFailureIsAFailedSend(t *testing.T) {
	t.Parallel()

	h := &hub{}
	m := newMeter(t)
	r := start(t, on(h, broadcast.Config{}, m.option(), ignoring("cache.evict")))

	err := r.Sender.Broadcast(t.Context(), "cache.evict", make(chan int))

	require.ErrorIs(t, err, broadcast.ErrEncodeFailed)
	assert.Contains(t, err.Error(), "chan int")
	assert.Empty(t, h.published(t))
	assert.Equal(t, int64(1), m.sum(t, "messaging.client.sent.messages",
		attribute.String("messaging.destination.name", "cache.evict"),
		attribute.String("error.type", "encode_failed"),
	))
}

var (
	_ broadcast.Backend      = broadcast.Local{}
	_ broadcast.Publisher    = broadcast.Local{}
	_ broadcast.Subscription = broadcast.Local{}
)

func TestBroadcastOnATopicNobodySubscribesTo(t *testing.T) {
	t.Parallel()

	var got collector[string]

	h := &hub{}
	m := newMeter(t)
	r := start(t, receiving(h, broadcast.Config{}, m.option(), got.subscribe("cache.evict")))

	err := r.Sender.Broadcast(t.Context(), "cache.flush", "a")

	require.ErrorIs(t, err, broadcast.ErrUndeclared)
	assert.Contains(t, err.Error(), `"cache.flush"`)
	assert.Empty(t, h.published(t), "nothing reaches the backend")
	assert.Empty(t, got.values())
	assert.Equal(t, int64(1), m.sum(t, "messaging.client.sent.messages",
		attribute.String("messaging.destination.name", "invalid"),
		attribute.String("error.type", "undeclared"),
	), "counted under a fixed destination")
	assert.Zero(t, m.sum(t, "messaging.client.sent.messages",
		attribute.String("messaging.destination.name", "cache.flush"),
	), "the refused topic never becomes a label")
}

func TestBroadcastChecksTheTopicsFormFirst(t *testing.T) {
	t.Parallel()

	r := start(t, on(&hub{}, broadcast.Config{}, ignoring("cache.evict")))

	require.ErrorIs(t, r.Sender.Broadcast(t.Context(), "cache:flush", "a"), broadcast.ErrInvalidTopic)
	require.ErrorIs(t, r.Sender.Broadcast(t.Context(), broadcast.HeartbeatTopic, "a"), broadcast.ErrReservedTopic)
}

func TestBroadcastOnATopicOnlyASkipSelfSubscriberTakes(t *testing.T) {
	t.Parallel()

	var skipping collector[string]

	h := &hub{}
	r := start(t, receiving(h, broadcast.Config{}, skipping.subscribe("cache.evict", broadcast.SkipSelf())))

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"))
	assert.Len(t, h.published(t), 1)
}

func TestBroadcastFromACommandWithoutTheRunner(t *testing.T) {
	t.Parallel()

	var got collector[string]

	h := &hub{}
	r := start(t, on(h, broadcast.Config{}, got.subscribe("cache.evict")))

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"))
	assert.Len(t, h.published(t), 1)
	assert.Zero(t, h.subOpens.Load(), "the command doesn't subscribe")
}

func TestBroadcastOnATopicWithCapitals(t *testing.T) {
	t.Parallel()

	var got collector[string]

	h := &hub{}
	r := start(t, receiving(h, broadcast.Config{}, got.subscribe("Cache.Evict")))

	require.NoError(t, r.Sender.Broadcast(t.Context(), "Cache.Evict", "a"))
	assert.Equal(t, []string{"a"}, got.waitFor(t, 1))
}

func TestHandBuiltBroadcasterWithoutAReceiverRefusesEveryTopic(t *testing.T) {
	t.Parallel()

	h := &hub{}
	lc := fxtest.NewLifecycle(t)
	b, err := broadcast.NewBroadcaster(broadcast.BroadcasterParams{
		Lifecycle: lc,
		Config:    broadcast.Config{Mode: fakeMode},
		Backend:   h.backend(),
	})
	require.NoError(t, err)

	lc.RequireStart()
	t.Cleanup(lc.RequireStop)

	require.ErrorIs(t, b.Broadcast(t.Context(), "cache.evict", "a"), broadcast.ErrUndeclared)
	assert.Empty(t, h.published(t))
}
