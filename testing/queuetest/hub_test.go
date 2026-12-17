package queuetest_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/queue"
	"go.saifmahmud.name/pkg/testing/queuetest"
)

// order is the value tests send.
type order struct {
	ID int `json:"id"`
}

// runnersParams collects a test app's kernelrun runners.
type runnersParams struct {
	fx.In

	Runners []kernelrun.Runner `group:"kernelrun:runner"`
}

// service starts an app on hub, with queue's runner and opts, runs its runners, waits for its worker to serve, and
// stops it all when the test ends. It returns the app's Sender.
func service(t *testing.T, hub *queuetest.Hub, opts ...fx.Option) queue.Sender {
	t.Helper()

	var (
		sender  queue.Sender
		worker  *queue.Worker
		runners []kernelrun.Runner
	)

	app := fxtest.New(t,
		fx.NopLogger,
		queue.Module,
		queue.ProvideRunner(),
		fx.Supply(queue.Config{Mode: "memory"}),
		queue.WithSettings(queue.Settings{MaxAttempts: 2, RetryDelay: time.Millisecond}),
		queue.ProvideBackend("memory", hub.Backend),
		fx.Options(opts...),
		fx.Populate(&sender, &worker),
		fx.Invoke(func(p runnersParams) { runners = p.Runners }),
	)

	app.RequireStart()

	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))

	var wg sync.WaitGroup

	for _, rn := range runners {
		wg.Go(func() { _ = rn.Func(ctx) })
	}

	t.Cleanup(func() {
		cancel()
		wg.Wait()
		app.RequireStop()
	})

	check := worker.Check()

	require.Eventually(t, func() bool { return check(t.Context()) == nil }, 5*time.Second, time.Millisecond)

	return sender
}

// handleOrders registers fn as the handler of the orders queue.
func handleOrders(fn func(context.Context, order) error) fx.Option {
	return queue.ProvideHandler[order]("orders", func() func(context.Context, order) error { return fn })
}

func TestHubLinksTwoApps(t *testing.T) {
	t.Parallel()

	hub := &queuetest.Hub{}
	got := make(chan order, 1)

	service(t, hub, handleOrders(func(_ context.Context, o order) error {
		got <- o

		return nil
	}))

	sender := service(t, hub, queue.DeclareQueue("orders"))

	require.NoError(t, sender.Send(t.Context(), "orders", order{ID: 7}))

	select {
	case o := <-got:
		assert.Equal(t, order{ID: 7}, o)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the handler wasn't called")
	}
}

func TestHubsShareNothing(t *testing.T) {
	t.Parallel()

	first, second := &queuetest.Hub{}, &queuetest.Hub{}

	service(t, first, handleOrders(func(context.Context, order) error { return nil }))

	sender := service(t, second, queue.DeclareQueue("orders"))

	require.ErrorIs(t, sender.Send(t.Context(), "orders", order{ID: 7}), queue.ErrNoRoute,
		"the other hub's queue is out of reach")
}

func TestHubExposesDeadLetters(t *testing.T) {
	t.Parallel()

	hub := &queuetest.Hub{}
	sender := service(t, hub, handleOrders(func(context.Context, order) error {
		return queue.ErrDeadLetter
	}))

	require.NoError(t, sender.Send(t.Context(), "orders", order{ID: 7}))
	require.Eventually(t, func() bool { return len(hub.DeadLetters("orders")) == 1 }, 5*time.Second, time.Millisecond)

	var got order

	require.NoError(t, json.Unmarshal(hub.DeadLetters("orders")[0].Body, &got))
	assert.Equal(t, order{ID: 7}, got)
	assert.Empty(t, hub.DeadLetters("invoices"))
}

func TestHubAppliesThePolicy(t *testing.T) {
	t.Parallel()

	hub := &queuetest.Hub{}
	attempts := make(chan int, 2)
	sender := service(t, hub, handleOrders(func(ctx context.Context, _ order) error {
		info, _ := queue.DeliveryFrom(ctx)

		attempts <- info.Attempt

		return errFailing
	}))

	require.NoError(t, sender.Send(t.Context(), "orders", order{ID: 7}))
	require.Eventually(t, func() bool { return len(hub.DeadLetters("orders")) == 1 }, 5*time.Second, time.Millisecond)
	assert.Equal(t, 1, <-attempts)
	assert.Equal(t, 2, <-attempts, "retried once, then dead-lettered at MaxAttempts")
}

// errFailing is a transient failure tests' handlers return.
var errFailing = errors.New("failing")
