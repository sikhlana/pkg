package queuetest_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/queue"
	"go.saifmahmud.name/pkg/testing/queuetest"
)

// Interface check for the Spy.
var _ queue.Sender = (*queuetest.Spy)(nil)

func TestSpyRecordsInOrder(t *testing.T) {
	t.Parallel()

	var spy queuetest.Spy

	require.NoError(t, spy.Send(t.Context(), "orders", "a", queue.WithID("order-1")))
	require.NoError(t, spy.Send(t.Context(), "invoices", "b"))
	assert.Equal(t, []queuetest.Call{
		{Queue: "orders", Value: "a"},
		{Queue: "invoices", Value: "b"},
	}, spy.Calls())
}

func TestSpyFailsUntilCleared(t *testing.T) {
	t.Parallel()

	errDown := errors.New("down")

	var spy queuetest.Spy

	spy.SetError(errDown)

	require.ErrorIs(t, spy.Send(t.Context(), "orders", "a"), errDown)

	spy.SetError(nil)

	require.NoError(t, spy.Send(t.Context(), "orders", "b"))
	assert.Equal(t, []queuetest.Call{
		{Queue: "orders", Value: "a"},
		{Queue: "orders", Value: "b"},
	}, spy.Calls(), "a failed send is still recorded")
}

// checkout is code under test that sends through the Sender it's given.
type checkout struct {
	sender queue.Sender
}

// place sends id to orders.
func (c checkout) place(ctx context.Context, id string) error {
	return c.sender.Send(ctx, "orders", id)
}

func TestSpyReplacesTheProducer(t *testing.T) {
	t.Parallel()

	spy := &queuetest.Spy{}
	broker := &openCounter{}

	var c checkout

	app := fxtest.New(t,
		fx.NopLogger,
		queue.Module,
		fx.Supply(queue.Config{Mode: "broker"}),
		queue.ProvideBackend("broker", func() queue.Backend { return broker }),
		fx.Provide(func(s queue.Sender) checkout { return checkout{sender: s} }),
		fx.Decorate(func() queue.Sender { return spy }),
		fx.Populate(&c),
	)

	app.RequireStart()
	t.Cleanup(app.RequireStop)

	require.NoError(t, c.place(t.Context(), "order-1"))
	assert.Equal(t, []queuetest.Call{{Queue: "orders", Value: "order-1"}}, spy.Calls(),
		"orders is declared nowhere in the app: the spy takes it, where the real producer would refuse it")
	assert.Zero(t, broker.opens.Load(), "the real producer isn't built, so the backend's send half never opens")
}

// openCounter is a backend that counts the send halves opened on it and opens none.
type openCounter struct {
	opens atomic.Int32
}

// OpenSender counts the call and fails.
func (o *openCounter) OpenSender(context.Context) (queue.SendCloser, error) {
	o.opens.Add(1)

	return nil, errors.New("no broker in this test")
}

// OpenReceiver fails.
func (*openCounter) OpenReceiver(context.Context, string, queue.ReceiveOptions) (queue.Receiver, error) {
	return nil, errors.New("no broker in this test")
}
