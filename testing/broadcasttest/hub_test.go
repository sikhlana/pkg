package broadcasttest_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/testing/broadcasttest"
)

func TestTwoAppsOnOneHub(t *testing.T) {
	t.Parallel()

	var a, b collector

	hub := broadcasttest.NewHub()
	ra := start(t, hub, a.subscribe())

	start(t, hub, b.subscribe())

	require.NoError(t, ra.Sender.Broadcast(t.Context(), "cache.evict", "k"))
	assert.Equal(t, []string{"k"}, b.waitFor(t, 1))
}

func TestHubEchoIsDroppedByTheCore(t *testing.T) {
	t.Parallel()

	var got collector

	r := start(t, broadcasttest.NewHub(), got.subscribe())

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "first"))
	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "second"))

	// The hub echoes each frame back before Broadcast returns, and a topic's messages are handled in order, so once
	// "second" is handled no echo of "first" is left to run.
	assert.Equal(t, []string{"first", "second"}, got.waitFor(t, 2))
	assert.Equal(t, []string{"first", "second"}, got.values())
}

func TestSeparateHubs(t *testing.T) {
	t.Parallel()

	var a, b collector

	ra := start(t, broadcasttest.NewHub(), a.subscribe())
	rb := start(t, broadcasttest.NewHub(), b.subscribe())

	require.NoError(t, ra.Sender.Broadcast(t.Context(), "cache.evict", "from a"))
	require.NoError(t, rb.Sender.Broadcast(t.Context(), "cache.evict", "from b"))
	require.NoError(t, ra.Sender.Broadcast(t.Context(), "cache.evict", "marker"))

	// Anything crossing from b's hub would have been queued behind "from a" and ahead of the marker.
	assert.Equal(t, []string{"from a", "marker"}, a.waitFor(t, 2), "nothing crossed from the other hub")
	assert.Equal(t, []string{"from b"}, b.waitFor(t, 1))
}

func TestHubServeReturnsNilWhenItsContextEnds(t *testing.T) {
	t.Parallel()

	sub, err := broadcasttest.NewHub().Backend().OpenSubscriber(t.Context(), []string{"cache.evict"})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- sub.Serve(ctx, func(context.Context, []byte) {}) }()

	cancel()

	select {
	case serveErr := <-done:
		require.NoError(t, serveErr)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "Serve didn't return when its context ended")
	}
}

func TestHubClosedSubscriptionReceivesNothing(t *testing.T) {
	t.Parallel()

	backend := broadcasttest.NewHub().Backend()

	sub, err := backend.OpenSubscriber(t.Context(), []string{"cache.evict"})
	require.NoError(t, err)

	pub, err := backend.OpenPublisher(t.Context())
	require.NoError(t, err)

	// A frame published before Serve is held and handed over as Serve starts, so receiving it shows the subscription
	// serving.
	require.NoError(t, pub.Publish(t.Context(), "cache.evict", []byte("before")))

	frames := make(chan []byte, 1)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- sub.Serve(ctx, func(_ context.Context, f []byte) { frames <- f }) }()

	t.Cleanup(func() {
		cancel()
		<-done
	})

	select {
	case f := <-frames:
		require.Equal(t, "before", string(f))
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the held frame never arrived")
	}

	require.NoError(t, sub.Close(t.Context()))
	require.NoError(t, pub.Publish(t.Context(), "cache.evict", []byte("after")))
	assert.Empty(t, frames, "a publish after Close returned isn't delivered")
}
