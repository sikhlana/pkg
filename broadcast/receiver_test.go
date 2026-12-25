package broadcast_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/codec"
)

// errHandler is a subscriber's failure.
var errHandler = errors.New("handler failed")

func TestTwoReplicas(t *testing.T) {
	t.Parallel()

	var a, b collector[string]

	h := &hub{}
	ra := start(t, receiving(h, broadcast.Config{}, a.subscribe("cache.evict")))

	start(t, receiving(h, broadcast.Config{}, b.subscribe("cache.evict")))

	require.NoError(t, ra.Sender.Broadcast(t.Context(), "cache.evict", "k"))
	assert.Equal(t, []string{"k"}, b.waitFor(t, 1))
	assert.Equal(t, []string{"k"}, a.waitFor(t, 1))
}

func TestNoSubscriberForTheTopic(t *testing.T) {
	t.Parallel()

	var other collector[string]

	h := &hub{}
	sender := start(t, on(h, broadcast.Config{}, ignoring("cache.evict", "other")))

	start(t, receiving(h, broadcast.Config{}, other.subscribe("other")))

	require.NoError(t, sender.Sender.Broadcast(t.Context(), "cache.evict", "k"))
	h.inject(t.Context(), "cache.evict", rawFrame(t, "cache.evict", "application/json", `"k"`))
	require.NoError(t, sender.Sender.Broadcast(t.Context(), "other", "marker"))
	assert.Equal(t, []string{"marker"}, other.waitFor(t, 1))
}

func TestFailingSubscriberDoesntStopTheOthers(t *testing.T) {
	t.Parallel()

	failing := collector[string]{fail: errHandler}

	var ok collector[string]

	h := &hub{}
	logs := &recorder{}
	m := newMeter(t)
	sender := start(t, on(h, broadcast.Config{}, ignoring("cache.evict")))

	start(t, receiving(h, broadcast.Config{},
		failing.subscribe("cache.evict"),
		ok.subscribe("cache.evict"),
		fx.Supply(slog.New(logs)),
		m.option(),
	))

	require.NoError(t, sender.Sender.Broadcast(t.Context(), "cache.evict", "k"))
	assert.Equal(t, []string{"k"}, ok.waitFor(t, 1))
	assert.Equal(t, []string{"k"}, failing.waitFor(t, 1))

	// Each call is counted, and a failed one then logged, only once its subscriber has returned.
	require.Eventually(t, func() bool {
		return logs.warnings("broadcast subscriber failing") == 1 &&
			m.processed(t, attribute.String("messaging.destination.name", "cache.evict"),
				attribute.String("messaging.system", "broadcast.fake"),
			) == 2
	}, 5*time.Second, time.Millisecond)
	assert.Equal(t, uint64(1), m.failures(t, "cache.evict"))
}

func TestReceiverThatWasntRunning(t *testing.T) {
	t.Parallel()

	var got collector[string]

	h := &hub{}
	sender := start(t, on(h, broadcast.Config{}, ignoring("cache.evict")))

	require.NoError(t, sender.Sender.Broadcast(t.Context(), "cache.evict", "before"))

	start(t, receiving(h, broadcast.Config{}, got.subscribe("cache.evict")))

	require.NoError(t, sender.Sender.Broadcast(t.Context(), "cache.evict", "after"))
	assert.Equal(t, []string{"after"}, got.waitFor(t, 1))
}

func TestTopicMessagesAreHandledInOrder(t *testing.T) {
	t.Parallel()

	var (
		mu  sync.Mutex
		log []string
	)

	record := func(name string) func() func(context.Context, string) error {
		return func() func(context.Context, string) error {
			return func(_ context.Context, v string) error {
				mu.Lock()

				log = append(log, name+" start "+v)
				mu.Unlock()

				time.Sleep(5 * time.Millisecond)

				mu.Lock()

				log = append(log, name+" end "+v)
				mu.Unlock()

				return nil
			}
		}
	}

	h := &hub{}
	sender := start(t, on(h, broadcast.Config{}, ignoring("cache.evict")))

	start(t, receiving(h, broadcast.Config{},
		broadcast.ProvideSubscriber[string]("cache.evict", record("x")),
		broadcast.ProvideSubscriber[string]("cache.evict", record("y")),
	))

	require.NoError(t, sender.Sender.Broadcast(t.Context(), "cache.evict", "1"))
	require.NoError(t, sender.Sender.Broadcast(t.Context(), "cache.evict", "2"))

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()

		return len(log) == 8
	}, 5*time.Second, time.Millisecond)

	mu.Lock()
	defer mu.Unlock()

	for i := 0; i < len(log); i += 2 {
		assert.Equal(
			t,
			strings.Replace(log[i], " start ", " end ", 1),
			log[i+1],
			"a subscriber finishes before the next",
		)
	}

	assert.Equal(t, []string{"1", "1", "1", "1", "2", "2", "2", "2"}, lastChars(log))
}

func TestSlowTopicDoesntHoldUpAnother(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})

	var fast collector[string]

	r := start(t, receiving(&hub{}, broadcast.Config{},
		broadcast.ProvideSubscriber[string]("a", func() func(context.Context, string) error {
			return func(context.Context, string) error {
				<-release

				return nil
			}
		}),
		fast.subscribe("b"),
	))

	t.Cleanup(func() { close(release) })
	require.NoError(t, r.Sender.Broadcast(t.Context(), "a", "stuck"))
	require.NoError(t, r.Sender.Broadcast(t.Context(), "b", "free"))
	assert.Equal(t, []string{"free"}, fast.waitFor(t, 1))
}

func TestFullTopicQueueDropsTheNewest(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	started := make(chan struct{}, 1)
	logs := &recorder{}
	m := newMeter(t)

	var fast collector[string]

	r := start(t, receiving(&hub{}, broadcast.Config{}, broadcast.WithSettings(broadcast.Settings{QueueSize: 2}),
		broadcast.ProvideSubscriber[string]("a", func() func(context.Context, string) error {
			return func(context.Context, string) error {
				select {
				case started <- struct{}{}:
				default:
				}

				<-release

				return nil
			}
		}),
		fast.subscribe("b"),
		fx.Supply(slog.New(logs)),
		m.option(),
	))

	t.Cleanup(func() { close(release) })
	require.NoError(t, r.Sender.Broadcast(t.Context(), "a", "in hand"))
	<-started

	for range 5 {
		require.NoError(t, r.Sender.Broadcast(t.Context(), "a", "more"))
	}

	require.NoError(t, r.Sender.Broadcast(t.Context(), "b", "free"))
	assert.Equal(t, []string{"free"}, fast.waitFor(t, 1))
	assert.Equal(t, int64(3), m.sum(t, "broadcast.dropped.messages",
		attribute.String("messaging.destination.name", "a"),
		attribute.String("broadcast.drop.reason", "queue_full"),
	))
	assert.Equal(t, 1, logs.warnings("dropping broadcast messages: topic queue full"),
		"a burst of drops logs once")
}

func TestReceivingNeedsTheRunner(t *testing.T) {
	t.Parallel()

	var got collector[string]

	h := &hub{}
	r := start(t, on(h, broadcast.Config{}, got.subscribe("cache.evict")))
	check := r.Receiver.Check()

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "k"))
	assert.Len(t, h.published(t), 1, "the broadcast is sent")
	assert.Zero(t, h.subOpens.Load(), "the subscribe half is never opened")
	require.ErrorIs(t, check(t.Context()), broadcast.ErrNotServing)
	assert.Empty(t, got.values())
}

func TestCorruptFrameIsDroppedAndCounted(t *testing.T) {
	t.Parallel()

	var got collector[string]

	h := &hub{}
	m := newMeter(t)
	r := start(t, receiving(h, broadcast.Config{}, got.subscribe("cache.evict"), m.option()))

	h.inject(t.Context(), "cache.evict", []byte{0xff, 0xff, 0xff})
	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "marker"))
	assert.Equal(t, []string{"marker"}, got.waitFor(t, 1))
	assert.Equal(t, int64(1), m.sum(t, "broadcast.dropped.messages",
		attribute.String("broadcast.drop.reason", "undecodable_frame"),
	))
}

func TestOpenSubscriberGetsEveryTopicAndTheHeartbeat(t *testing.T) {
	t.Parallel()

	var a, b collector[string]

	h := &hub{}

	start(t, receiving(h, broadcast.Config{}, b.subscribe("b"), a.subscribe("a"), a.subscribe("a")))

	h.openedTopicMu.Lock()
	defer h.openedTopicMu.Unlock()

	assert.Equal(t, [][]string{{"a", "b", broadcast.HeartbeatTopic}}, h.openedTopics)
}

func TestReceiverCheck(t *testing.T) {
	t.Parallel()

	app := build(t, receiving(&hub{}, broadcast.Config{}))
	check := app.replica.Receiver.Check()

	require.ErrorIs(t, check(t.Context()), broadcast.ErrNotServing, "started, not serving yet")

	app.run()
	require.Eventually(t, func() bool { return check(t.Context()) == nil }, 5*time.Second, time.Millisecond)

	app.stopRunning()
	require.ErrorIs(t, check(t.Context()), broadcast.ErrNotServing, "stopped serving")
}

// lastChars returns the last character of each entry.
func lastChars(entries []string) []string {
	out := make([]string, 0, len(entries))

	for _, e := range entries {
		out = append(out, e[len(e)-1:])
	}

	return out
}

func TestPanickingSubscriberIsItsOwnFailure(t *testing.T) {
	t.Parallel()

	var ok collector[string]

	logs := &recorder{}
	m := newMeter(t)
	r := start(t, receiving(&hub{}, broadcast.Config{Mode: "local"},
		broadcast.ProvideSubscriber[string]("cache.evict", func() func(context.Context, string) error {
			return func(_ context.Context, v string) error {
				panic("subscriber bug on " + v)
			}
		}),
		ok.subscribe("cache.evict"),
		fx.Supply(slog.New(logs)),
		m.option(),
	))

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"))
	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "b"))
	assert.Equal(t, []string{"a", "b"}, ok.waitFor(t, 2), "the other subscriber runs and the process keeps serving")
	require.Eventually(t, func() bool { return m.failures(t, "cache.evict") == 2 }, 5*time.Second, time.Millisecond)

	errs := logs.failures("error")

	require.Len(t, errs, 1, "one episode, one record")
	assert.Contains(t, errs[0], broadcast.ErrSubscriberPanic.Error())
	assert.Contains(t, errs[0], "subscriber bug on a")

	stacks := logs.failures("stack")

	require.Len(t, stacks, 1)
	assert.Contains(t, stacks[0], "TestPanickingSubscriberIsItsOwnFailure", "the stack reaches the panicking handler")
	require.NoError(t, r.Receiver.Check()(t.Context()))
}

func TestMessageNoCodecDecodesForASubscriber(t *testing.T) {
	t.Parallel()

	var (
		keys collector[key]
		raw  collector[[]byte]
	)

	h := &hub{}
	logs := &recorder{}
	m := newMeter(t)

	start(t, receiving(h, broadcast.Config{},
		broadcast.ProvideCodec(func() codec.Codec { return rawBytes{} }),
		keys.subscribe("fields"),
		raw.subscribe("fields"),
		fx.Supply(slog.New(logs)),
		m.option(),
	))

	h.inject(t.Context(), "fields", rawFrame(t, "fields", "application/x-protobuf", "\x0a\x01a"))

	assert.Equal(t, [][]byte{[]byte("\x0a\x01a")}, raw.waitFor(t, 1), "the subscriber a codec decodes for still runs")

	// A failed call is counted, then logged.
	require.Eventually(t, func() bool { return len(logs.failures("error")) == 1 }, 5*time.Second, time.Millisecond)
	assert.Contains(t, logs.failures("error")[0], broadcast.ErrNoDecoder.Error())
	assert.Equal(t, uint64(1), m.failures(t, "fields"))
	assert.Empty(t, keys.values())
}

func TestNoSubscriberRunsAfterTheReceiverStops(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	started := make(chan struct{}, 1)

	var got collector[string]

	a := build(t, receiving(&hub{}, broadcast.Config{Mode: "local"},
		broadcast.ProvideSubscriber[string]("cache.evict", func() func(context.Context, string) error {
			return func(ctx context.Context, v string) error {
				if v == "in hand" {
					started <- struct{}{}

					<-release
				}

				return got.handle(ctx, v)
			}
		}),
	))

	a.run()

	check := a.Receiver.Check()

	require.Eventually(t, func() bool { return check(t.Context()) == nil }, 5*time.Second, time.Millisecond)
	require.NoError(t, a.Sender.Broadcast(t.Context(), "cache.evict", "in hand"))
	<-started

	for range 20 {
		require.NoError(t, a.Sender.Broadcast(t.Context(), "cache.evict", "queued"))
	}

	a.cancel()
	close(release)
	a.stopRunning()

	assert.Equal(t, []string{"in hand"}, got.values(), "the queued messages are dropped, not handled")
}

func TestFailureEpisodeLogsOnce(t *testing.T) {
	t.Parallel()

	var flaky collector[string]

	logs := &recorder{}
	r := start(t, receiving(&hub{}, broadcast.Config{Mode: "local"},
		flaky.subscribe("cache.evict"),
		fx.Supply(slog.New(logs)),
	))

	send := func(v string, fail error, n int) {
		flaky.setFail(fail)
		require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", v))
		flaky.waitFor(t, n)
	}

	send("a", errHandler, 1)
	send("b", errHandler, 2)
	send("c", errHandler, 3)
	assert.Equal(t, 1, logs.warnings("broadcast subscriber failing"), "one episode, one record")
	assert.Equal(t, []string{"string"}, logs.failures("type"),
		"the subscriber is named by the type it decodes into")
	assert.Equal(t, []string{"cache.evict"}, logs.failures("topic"))

	send("d", nil, 4)
	send("e", errHandler, 5)

	require.Eventually(t, func() bool {
		return logs.warnings("broadcast subscriber failing") == 2
	}, 5*time.Second, time.Millisecond, "a success ends the episode")
}

func TestUndecodableFramesLogOncePerRun(t *testing.T) {
	t.Parallel()

	var got collector[string]

	h := &hub{}
	logs := &recorder{}
	m := newMeter(t)
	r := start(t, receiving(h, broadcast.Config{}, got.subscribe("cache.evict"), fx.Supply(slog.New(logs)), m.option()))

	// The receiver's own first heartbeat is a good frame too, and would end the run if it came among the bad ones.
	require.Eventually(t, func() bool { return h.heartbeats(t) > 0 }, 5*time.Second, time.Millisecond)

	for range 5 {
		h.inject(t.Context(), "cache.evict", []byte{0xff, 0xff, 0xff})
	}

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "good"))
	h.inject(t.Context(), "cache.evict", []byte{0xff, 0xff, 0xff})
	got.waitFor(t, 1)

	assert.Equal(t, int64(6), m.sum(t, "broadcast.dropped.messages",
		attribute.String("broadcast.drop.reason", "undecodable_frame"),
	))
	assert.Equal(t, 2, logs.warnings("dropping broadcast frames"), "a good frame ends the run")
}

func TestFailuresCarryTheirOwnErrorType(t *testing.T) {
	t.Parallel()

	h := &hub{}
	m := newMeter(t)

	start(t, receiving(h, broadcast.Config{},
		broadcast.ProvideSubscriber[key]("cache.evict", func() func(context.Context, key) error {
			return func(context.Context, key) error { panic("bug") }
		}),
		m.option(),
	))

	h.inject(t.Context(), "cache.evict", rawFrame(t, "cache.evict", "application/json", `{"key":"a"}`))
	h.inject(t.Context(), "cache.evict", rawFrame(t, "cache.evict", "application/x-protobuf", "\x0a"))

	require.Eventually(t, func() bool { return m.failures(t, "cache.evict") == 2 }, 5*time.Second, time.Millisecond)
	assert.Equal(t, uint64(1), m.processed(t, attribute.String("error.type", "subscriber_panic")))
	assert.Equal(t, uint64(1), m.processed(t, attribute.String("error.type", "no_decoder")))
}

func TestHandBuiltReceiverReceives(t *testing.T) {
	t.Parallel()

	var got collector[string]

	h := &hub{}
	cfg := broadcast.Config{Mode: fakeMode}
	receiver, err := broadcast.NewReceiver(broadcast.Settings{}, broadcast.ReceiverParams{
		Config:      cfg,
		Backend:     h.backend(),
		Subscribers: []broadcast.Subscriber{broadcast.NewSubscriber("cache.evict", got.handle)},
	})
	require.NoError(t, err)

	lc := fxtest.NewLifecycle(t)
	own, err := broadcast.NewBroadcaster(broadcast.BroadcasterParams{
		Lifecycle: lc,
		Config:    cfg,
		Backend:   h.backend(),
		Receiver:  receiver,
	})
	require.NoError(t, err)

	require.ErrorIs(t, receiver.Serve(t.Context()), broadcast.ErrNotServing, "Serve before Start")

	lc.Append(fx.Hook{OnStart: receiver.Start, OnStop: receiver.Stop})
	lc.RequireStart()

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- receiver.Serve(ctx) }()

	check := receiver.Check()

	// The hub too, or it may hold the peer's message until after the local copy of the receiver's own.
	require.Eventually(t, func() bool { return check(t.Context()) == nil && h.serving() }, 5*time.Second,
		time.Millisecond)

	peer := newBroadcaster(t, h, tracetest.NewSpanRecorder())

	require.NoError(t, peer.Broadcast(t.Context(), "cache.evict", "from a peer"))
	require.NoError(t, own.Broadcast(t.Context(), "cache.evict", "its own"))
	assert.Equal(t, []string{"from a peer", "its own"}, got.waitFor(t, 2))

	cancel()
	require.NoError(t, <-done)
	lc.RequireStop()
}

func TestServeAgainDeliversNoStaleMessages(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	started := make(chan struct{}, 1)

	var got collector[string]

	a := build(t, receiving(&hub{}, broadcast.Config{Mode: "local"},
		broadcast.ProvideSubscriber[string]("cache.evict", func() func(context.Context, string) error {
			return func(ctx context.Context, v string) error {
				if v == "in hand" {
					started <- struct{}{}

					<-release
				}

				return got.handle(ctx, v)
			}
		}),
	))
	check := a.Receiver.Check()
	serving := func() bool { return check(t.Context()) == nil }

	a.run()
	require.Eventually(t, serving, 5*time.Second, time.Millisecond)
	require.NoError(t, a.Sender.Broadcast(t.Context(), "cache.evict", "in hand"))
	<-started

	for range 5 {
		require.NoError(t, a.Sender.Broadcast(t.Context(), "cache.evict", "stale"))
	}

	a.cancel()
	close(release)
	a.stopRunning()

	a.run()
	require.Eventually(t, serving, 5*time.Second, time.Millisecond)
	require.NoError(t, a.Sender.Broadcast(t.Context(), "cache.evict", "fresh"))
	assert.Equal(t, []string{"in hand", "fresh"}, got.waitFor(t, 2))
}

func TestLocalCopyWhileNotServingIsCounted(t *testing.T) {
	t.Parallel()

	var got collector[string]

	m := newMeter(t)
	r := start(t, on(&hub{}, broadcast.Config{}, got.subscribe("cache.evict"), m.option()))

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"))
	assert.Equal(t, int64(1), m.sum(t, "broadcast.dropped.messages",
		attribute.String("messaging.destination.name", "cache.evict"),
		attribute.String("broadcast.drop.reason", "not_serving"),
	))
	assert.Empty(t, got.values())
}
