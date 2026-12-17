package broadcasttest_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/testing/broadcasttest"
)

func TestSpyRecordsInOrder(t *testing.T) {
	t.Parallel()

	var spy broadcasttest.Spy

	require.NoError(t, spy.Broadcast(t.Context(), "cache.evict", "a"))
	require.NoError(t, spy.Broadcast(t.Context(), "cache.evict", "b"))
	assert.Equal(t, []broadcasttest.Call{
		{Topic: "cache.evict", Value: "a"},
		{Topic: "cache.evict", Value: "b"},
	}, spy.Calls())
}

func TestSpyFailsUntilCleared(t *testing.T) {
	t.Parallel()

	errDown := errors.New("down")

	var spy broadcasttest.Spy

	spy.SetError(errDown)

	require.ErrorIs(t, spy.Broadcast(t.Context(), "cache.evict", "a"), errDown)

	spy.SetError(nil)

	require.NoError(t, spy.Broadcast(t.Context(), "cache.evict", "b"))
	assert.Equal(t, []broadcasttest.Call{
		{Topic: "cache.evict", Value: "a"},
		{Topic: "cache.evict", Value: "b"},
	}, spy.Calls(), "a failed broadcast is still recorded")
}

// evictor is code under test that broadcasts through the Sender it's given.
type evictor struct {
	sender broadcast.Sender
}

// evict broadcasts key on cache.evict.
func (e evictor) evict(ctx context.Context, key string) error {
	return e.sender.Broadcast(ctx, "cache.evict", key)
}

func TestSpyReplacesTheBroadcaster(t *testing.T) {
	t.Parallel()

	spy := &broadcasttest.Spy{}

	var e evictor

	app := fxtest.New(t,
		fx.NopLogger,
		broadcast.Module,
		broadcast.ProvideLocal(),
		fx.Supply(broadcast.Config{}),
		fx.Provide(func(s broadcast.Sender) evictor { return evictor{sender: s} }),
		fx.Decorate(func(broadcast.Sender) broadcast.Sender { return spy }),
		fx.Populate(&e),
	)

	app.RequireStart()
	t.Cleanup(app.RequireStop)

	require.NoError(t, e.evict(t.Context(), "a"))
	assert.Equal(t, []broadcasttest.Call{{Topic: "cache.evict", Value: "a"}}, spy.Calls(),
		"no subscriber in the app has cache.evict: the spy takes it, where the real broadcaster would refuse it")
}

var _ broadcast.Sender = (*broadcasttest.Spy)(nil)
