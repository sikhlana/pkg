package broadcast_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
)

func TestSeveralSubscribersPerTopic(t *testing.T) {
	t.Parallel()

	var (
		keys    collector[key]
		raw     collector[map[string]string]
		pointer collector[*key]
	)

	h := &hub{}
	sender := start(t, on(h, broadcast.Config{}, ignoring("cache.evict")))

	start(t, receiving(h, broadcast.Config{},
		keys.subscribe("cache.evict"),
		raw.subscribe("cache.evict"),
		pointer.subscribe("cache.evict"),
	))

	require.NoError(t, sender.Sender.Broadcast(t.Context(), "cache.evict", key{Key: "a"}))
	assert.Equal(t, []key{{Key: "a"}}, keys.waitFor(t, 1))
	assert.Equal(t, []map[string]string{{"key": "a"}}, raw.waitFor(t, 1))
	assert.Equal(t, []*key{{Key: "a"}}, pointer.waitFor(t, 1))
}

func TestSendersOwnSubscribersRunOnce(t *testing.T) {
	t.Parallel()

	var got collector[string]

	r := start(t, receiving(&hub{}, broadcast.Config{}, got.subscribe("cache.evict")))

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"))
	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "b"))

	// The hub has echoed both frames back by the time Broadcast returns, and a topic's messages are handled in order,
	// so once b is handled no echo of a is left to run.
	assert.Equal(t, []string{"a", "b"}, got.waitFor(t, 2))
	assert.Equal(t, []string{"a", "b"}, got.values())
}

func TestSkipSelf(t *testing.T) {
	t.Parallel()

	var skipping, own, peer collector[string]

	h := &hub{}
	r := start(t, receiving(h, broadcast.Config{},
		skipping.subscribe("cache.evict", broadcast.SkipSelf()),
		own.subscribe("cache.evict"),
	))

	start(t, receiving(h, broadcast.Config{}, peer.subscribe("cache.evict")))

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"))
	assert.Equal(t, []string{"a"}, own.waitFor(t, 1))
	assert.Equal(t, []string{"a"}, peer.waitFor(t, 1))
	assert.Empty(t, skipping.values())
}

func TestSkipSelfStillRunsForPeers(t *testing.T) {
	t.Parallel()

	var skipping collector[string]

	h := &hub{}
	peer := start(t, on(h, broadcast.Config{}, ignoring("cache.evict")))

	start(t, receiving(h, broadcast.Config{}, skipping.subscribe("cache.evict", broadcast.SkipSelf())))

	require.NoError(t, peer.Sender.Broadcast(t.Context(), "cache.evict", "a"))
	assert.Equal(t, []string{"a"}, skipping.waitFor(t, 1))
}

func TestSkippedCopiesLeaveTheQueueToPeers(t *testing.T) {
	t.Parallel()

	h, m := &hub{}, newMeter(t)
	got, release := make(chan string, 2), make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })

	r := start(t, receiving(h, broadcast.Config{}, broadcast.WithSettings(broadcast.Settings{QueueSize: 1}),
		broadcast.ProvideSubscriber[string]("cache.evict", func() func(context.Context, string) error {
			return func(_ context.Context, v string) error {
				got <- v

				<-release

				return nil
			}
		}, broadcast.SkipSelf()),
		m.option(),
	))
	peer := start(t, on(h, broadcast.Config{}, ignoring("cache.evict")))

	t.Cleanup(free)
	require.NoError(t, peer.Sender.Broadcast(t.Context(), "cache.evict", "in hand"))
	assert.Equal(t, "in hand", <-got)

	for range 2 {
		require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "own"))
	}

	require.NoError(t, peer.Sender.Broadcast(t.Context(), "cache.evict", "queued"))
	require.Zero(t, m.sum(t, "broadcast.dropped.messages"), "the peer's message finds room")
	assert.Equal(t, int64(2), m.sum(t, "messaging.client.consumed.messages"), "only the peer's messages count")

	free()
	assert.Equal(t, "queued", <-got)
}

func TestSkippedCopyWhileNotServingIsNotADrop(t *testing.T) {
	t.Parallel()

	var skipping collector[string]

	m := newMeter(t)
	r := start(t, on(&hub{}, broadcast.Config{}, skipping.subscribe("cache.evict", broadcast.SkipSelf()), m.option()))

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"))
	assert.Zero(t, m.sum(t, "broadcast.dropped.messages"))
}

func TestSubscriberOnAnInvalidTopicFailsStartup(t *testing.T) {
	t.Parallel()

	for _, topic := range []string{"", "cache:evict"} {
		t.Run(topic, func(t *testing.T) {
			t.Parallel()

			var got collector[string]

			err := buildErr(t, on(&hub{}, broadcast.Config{}, got.subscribe(topic)))

			require.ErrorIs(t, err, broadcast.ErrInvalidTopic)
			assert.Contains(t, err.Error(), `"`+topic+`"`)
		})
	}
}

func TestSubscriberOnAReservedTopicFailsStartup(t *testing.T) {
	t.Parallel()

	var got collector[string]

	err := buildErr(t, on(&hub{}, broadcast.Config{}, got.subscribe(broadcast.HeartbeatTopic)))

	require.ErrorIs(t, err, broadcast.ErrReservedTopic)
	assert.Contains(t, err.Error(), `"broadcast.heartbeat"`)
}

func TestSubscriberConstructorTakesTheGraph(t *testing.T) {
	t.Parallel()

	type prefix string

	got := make(chan string, 1)
	r := start(t, receiving(&hub{}, broadcast.Config{},
		fx.Supply(prefix("seen ")),
		broadcast.ProvideSubscriber[string]("cache.evict", func(p prefix) func(context.Context, string) error {
			return func(_ context.Context, v string) error {
				got <- string(p) + v

				return nil
			}
		}),
	))

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"))
	assert.Equal(t, "seen a", <-got)
}
