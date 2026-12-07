package broadcasttest_test

import (
	"testing"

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
