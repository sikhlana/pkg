package queue_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/queue"
)

func TestRunnerName(t *testing.T) {
	t.Parallel()

	a := build(t, receiving(newFakeBackend(), queue.Config{}))

	require.Len(t, a.runners, 1)
	assert.Equal(t, queue.DefaultRunnerName, a.runners[0].Name)
}

func TestWithoutTheRunnerSendsButReceivesNothing(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	called := false
	a := start(t, on(f, queue.Config{}, handle("orders", func(context.Context, order) error {
		called = true

		return nil
	})))

	require.Empty(t, a.runners)
	require.NoError(t, a.Sender.Send(t.Context(), "orders", order{ID: 1}))

	a.stop()

	assert.Equal(t, []string{"open-sender", "close-sender"}, f.recorded())
	assert.False(t, called)
}

func TestRunnerOpensTheSendHalfFirstAndClosesItLast(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	noop := func(context.Context, order) error { return nil }
	a := start(t, receiving(f, queue.Config{}, handle("orders", noop), handle("invoices", noop)))

	a.stop()

	assert.Equal(t, []string{
		"open-sender",
		"open-receiver:invoices",
		"open-receiver:orders",
		"close-receiver:orders",
		"close-receiver:invoices",
		"close-sender",
	}, f.recorded())
}

func TestRunnerUnderKernelrun(t *testing.T) {
	t.Parallel()

	got := make(chan order, 1)
	err := kernelrun.Run(t.Context(), kernelrun.Options{StopTimeout: 10 * time.Second},
		fx.NopLogger,
		queue.Module,
		fx.Supply(queue.Config{Mode: "local"}),
		queue.ProvideLocal(),
		queue.ProvideRunner(),
		handle("orders", func(_ context.Context, o order) error {
			got <- o

			return nil
		}),
		kernelrun.ProvideRunner("probe", func(s queue.Sender, w *queue.Worker) kernelrun.Func {
			return func(ctx context.Context) error {
				check := w.Check()

				for check(ctx) != nil {
					time.Sleep(time.Millisecond)
				}

				if err := s.Send(ctx, "orders", order{ID: 9}); err != nil {
					return err
				}

				select {
				case <-got:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}),
	)

	require.NoError(t, err)
}
