package queue_test

import (
	"context"
	"testing"
	"testing/synctest"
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

	got := f.recorded()

	require.Len(t, got, 6)
	assert.Equal(t, []string{"open-sender", "open-receiver:invoices", "open-receiver:orders"}, got[:3])
	assert.ElementsMatch(t, []string{"close-receiver:orders", "close-receiver:invoices"}, got[3:5], "closed together")
	assert.Equal(t, "close-sender", got[5])
}

func TestRunnerLeavesLaterStopHooksTimeInAnOutage(t *testing.T) {
	t.Parallel()

	noop := func(context.Context, order) error { return nil }

	// outageApp has two queues whose receivers hang as they close, and a hook that stops after them, as a telemetry
	// flush does, which records how long after began it ran.
	outageApp := func(f *fakeBackend, began *time.Time, flushed *time.Duration, opts ...fx.Option) *fx.App {
		f.closeHangs = true

		return fx.New(
			fx.NopLogger,
			fx.Invoke(func(lc fx.Lifecycle) {
				lc.Append(fx.StopHook(func() { *flushed = time.Since(*began) }))
			}),
			receiving(f, queue.Config{}, handle("orders", noop), handle("invoices", noop)),
			fx.Options(opts...),
			fx.Invoke(func(runnersParams) {}),
		)
	}

	t.Run("stopping", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			var (
				began   time.Time
				flushed time.Duration
			)

			app := outageApp(newFakeBackend(), &began, &flushed)
			require.NoError(t, app.Start(t.Context()))

			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()

			began = time.Now()

			require.ErrorIs(t, app.Stop(ctx), context.DeadlineExceeded)
			assert.Equal(t, 5*time.Second, flushed, "both receivers together took a third of the stop")
		})
	})

	t.Run("a start that fails part-way", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			var (
				began   time.Time
				flushed time.Duration
			)

			f := newFakeBackend()
			f.openRecvs["orders"] = errBroken

			app := outageApp(f, &began, &flushed)

			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()

			began = time.Now()

			require.ErrorIs(t, app.Start(ctx), errBroken)
			assert.Equal(t, 5*time.Second, flushed, "closing the one that opened leaves the rollback time")
		})
	})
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
