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

	a := build(t, receiving(newFakeBackend(), entry{}))

	require.Len(t, a.runners, 1)
	assert.Equal(t, "queue:main", a.runners[0].Name)
}

func TestWithoutTheRunnerSendsButReceivesNothing(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	called := false
	a := start(t, on(f, entry{}, handle("orders", func(context.Context, order) error {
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
	a := start(t, receiving(f, entry{}, handle("orders", noop), handle("invoices", noop)))

	a.stop()

	got := f.recorded()

	require.Len(t, got, 6)
	assert.Equal(t, []string{"open-sender", "open-receiver:invoices", "open-receiver:orders"}, got[:3])
	assert.ElementsMatch(t, []string{"close-receiver:orders", "close-receiver:invoices"}, got[3:5], "closed together")
	assert.Equal(t, "close-sender", got[5])
}

func TestRunnerOpensTheSendHalfBeforeWhatItsHandlersStart(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	a := launch(t, on(f, entry{}), queue.ProvideRunner("main"),
		queue.ProvideHandler[order]("main", "orders", func(lc fx.Lifecycle) func(context.Context, order) error {
			lc.Append(fx.StartStopHook(func() { f.record("start-store") }, func() { f.record("stop-store") }))

			return func(context.Context, order) error { return nil }
		}))

	a.stop()

	assert.Equal(t, []string{
		"open-sender", "start-store", "open-receiver:orders", "close-receiver:orders", "stop-store", "close-sender",
	}, f.recorded(), "a handler's store outlives the attempts that use it, and the send half both")
}

func TestRunnerLeavesLaterStopHooksTimeInAnOutage(t *testing.T) {
	t.Parallel()

	// outageApp has two queues whose receivers hang as they close, and a hook that stops after them, as a telemetry
	// flush does, which records how long after began it ran.
	outageApp := func(f *fakeBackend, began *time.Time, flushed *time.Duration, opts ...fx.Option) *fx.App {
		f.closeHangs = true

		return fx.New(
			fx.NopLogger,
			fx.Invoke(func(lc fx.Lifecycle) {
				lc.Append(fx.StopHook(func() { *flushed = time.Since(*began) }))
			}),
			receiving(f, entry{}, handle("orders", noop), handle("invoices", noop)),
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

	t.Run("stopping two brokers", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			var (
				began   time.Time
				flushed time.Duration
			)

			m, p := newFakeBackend(), newFakeBackend()
			m.closeHangs, p.closeHangs = true, true

			app := fx.New(
				fx.NopLogger,
				fx.Invoke(func(lc fx.Lifecycle) {
					lc.Append(fx.StopHook(func() { flushed = time.Since(began) }))
				}),
				onTwo(m, p, queue.ProvideRunner("main"), queue.ProvideRunner("partner"),
					handleOn("main", "orders", noop), handleOn("partner", "orders", noop)),
				fx.Invoke(func(runnersParams) {}),
			)
			require.NoError(t, app.Start(t.Context()))

			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()

			began = time.Now()

			require.ErrorIs(t, app.Stop(ctx), context.DeadlineExceeded)
			assert.Equal(t, 5*time.Second, flushed, "both brokers' receivers together took what one's do")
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

// handBack is a delivery whose broker takes 50ms to take it back, which says when its attempt was cut off and whether
// handing it back succeeded.
type handBack struct {
	*fakeDelivery

	began    *time.Time
	cutOff   time.Duration
	released error
}

// Release takes its time, failing when ctx ends first.
func (d *handBack) Release(ctx context.Context) error {
	d.cutOff = time.Since(*d.began)

	select {
	case <-time.After(50 * time.Millisecond):
	case <-ctx.Done():
	}

	d.released = ctx.Err()

	return ctx.Err()
}

// twoRunning is an app that runs the workers of main and partner, in a synctest bubble, each handling two queues: an
// attempt on long ends with its context, and one on stuck only once unblock closes.
type twoRunning struct {
	app      *fx.App
	runners  []kernelrun.Runner
	backends map[string]*fakeBackend
	unblock  chan struct{}

	// began is when the app last began to stop, and flushed how long after that a hook that stops after everything queue
	// does ran, as a telemetry flush would.
	began   time.Time
	flushed time.Duration
}

// runTwo builds a twoRunning whose runners are listed in order, which fx stops in reverse.
func runTwo(t *testing.T, order ...string) *twoRunning {
	t.Helper()

	a := &twoRunning{backends: map[string]*fakeBackend{"main": newFakeBackend(), "partner": newFakeBackend()}}

	opts := []fx.Option{
		queue.WithSettings(queue.Settings{HandlerTimeout: time.Hour}),
		fx.Invoke(func(p runnersParams) { a.runners = p.Runners }),
	}

	for _, broker := range order {
		opts = append(opts, queue.ProvideRunner(broker),
			handleOn(broker, "stuck", func(context.Context, struct{}) error {
				<-a.unblock

				return nil
			}),
			handleOn(broker, "long", func(ctx context.Context, _ struct{}) error {
				<-ctx.Done()

				return ctx.Err()
			}))
	}

	a.app = fx.New(
		fx.NopLogger,
		fx.Invoke(func(lc fx.Lifecycle) {
			lc.Append(fx.StopHook(func() { a.flushed = time.Since(a.began) }))
		}),
		onTwo(a.backends["main"], a.backends["partner"], opts...),
	)
	require.NoError(t, a.app.Err())

	return a
}

// start starts the app, runs its runners and gives each broker of stuck an attempt that ignores its context. It returns
// what ends the runners, and each broker's delivery on long, its attempt under way.
func (a *twoRunning) start(t *testing.T, stuck ...string) (context.CancelFunc, map[string]*handBack) {
	t.Helper()

	a.unblock = make(chan struct{})

	require.NoError(t, a.app.Start(t.Context()))

	ctx, stopRunning := context.WithCancel(t.Context())

	for _, rn := range a.runners {
		go func() { _ = rn.Func(ctx) }()
	}

	for _, broker := range stuck {
		a.backends[broker].push("stuck", newDelivery(jsonMessage(t, "s", struct{}{}), 1))
	}

	long := map[string]*handBack{}

	for broker, b := range a.backends {
		long[broker] = &handBack{fakeDelivery: newDelivery(jsonMessage(t, "l", struct{}{}), 1), began: &a.began}
		b.push("long", long[broker])
	}

	synctest.Wait()

	return stopRunning, long
}

// stop ends the runners and stops the app within timeout, then lets its stuck attempts go.
func (a *twoRunning) stop(t *testing.T, timeout time.Duration, stopRunning context.CancelFunc) error {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()

	a.began = time.Now()

	stopRunning()

	err := a.app.Stop(ctx)

	close(a.unblock)
	synctest.Wait()

	return err
}

func TestRunningWorkersDrainTogether(t *testing.T) {
	t.Parallel()

	// fx stops the one listed last first.
	for _, order := range [][]string{{"main", "partner"}, {"partner", "main"}} {
		t.Run(order[1]+" stopped first", func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				a := runTwo(t, order...)

				for _, round := range []string{"the first run", "after a restart"} {
					stopRunning, long := a.start(t, order...)
					require.NoError(t, a.stop(t, 30*time.Second, stopRunning), round)

					for broker, d := range long {
						assert.Equal(t, 25*time.Second, d.cutOff, "%s: when %s's attempt is cut off", round, broker)
						require.NoError(t, d.released, "%s: %s's message is handed back", round, broker)
					}
				}
			})
		})
	}
}

func TestOneBrokersStuckAttemptLeavesTheOthersTheirStop(t *testing.T) {
	t.Parallel()

	for _, order := range [][]string{{"main", "partner"}, {"partner", "main"}} {
		t.Run(order[1]+" stopped first", func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				a := runTwo(t, order...)
				stopRunning, long := a.start(t, "partner")

				require.NoError(t, a.stop(t, 30*time.Second, stopRunning))
				assert.Equal(t, 25*time.Second, long["main"].cutOff)
				require.NoError(t, long["main"].released)
				assert.Equal(t, 29500*time.Millisecond, a.flushed, "what one worker leaves of a stop, two leave too")
			})
		})
	}
}

func TestBrokerHangingAsItClosesLeavesTheOthersTheirDrain(t *testing.T) {
	t.Parallel()

	for _, order := range [][]string{{"main", "partner"}, {"partner", "main"}} {
		t.Run(order[1]+" stopped first", func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				a := runTwo(t, order...)
				a.backends["partner"].closeHangs = true

				stopRunning, long := a.start(t)

				// partner's halves hang from its cut-off, 5s before the deadline, until 1s before it.
				require.ErrorIs(t, a.stop(t, 15*time.Second, stopRunning), context.DeadlineExceeded)

				for broker, d := range long {
					assert.Equal(t, 10*time.Second, d.cutOff, broker)
					require.NoError(t, d.released, broker)
				}

				assert.Equal(t, 14*time.Second, a.flushed, "later stop hooks still get the last second")
			})
		})
	}
}

// acknowledged is a delivery that records its acknowledgement among its backend's events.
type acknowledged struct {
	*fakeDelivery

	f *fakeBackend
}

// Ack records the acknowledgement.
func (d acknowledged) Ack(context.Context) error {
	d.f.record("ack")

	return nil
}

func TestEachWorkerStopsBeforeItsOwnBrokerCloses(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var whileDraining []string

		m, p := newFakeBackend(), newFakeBackend()

		// partner's worker, which fx stops first, has nothing in flight, while main's drains for 3s.
		a := launch(t, onTwo(m, p, queue.ProvideRunner("main"), queue.ProvideRunner("partner"),
			handleOn("partner", "orders", noop),
			handleOn("main", "orders", func(context.Context, order) error {
				time.Sleep(3 * time.Second)

				whileDraining = p.recorded()

				return nil
			})))

		a.run()
		m.push("orders", acknowledged{fakeDelivery: newDelivery(jsonMessage(t, "m1", order{}), 1), f: m})
		synctest.Wait()

		a.stop()

		assert.Equal(t, []string{
			"open-sender", "open-receiver:orders", "ack", "close-receiver:orders", "close-sender",
		}, m.recorded(), "main's attempt may settle through its send half, which outlasts it")
		assert.Equal(t, []string{"open-sender", "open-receiver:orders", "close-receiver:orders", "close-sender"},
			whileDraining, "partner's broker doesn't wait for main's attempt")
	})
}

func TestWorkerThatFailsToStartIsNotStoppedWithTheOthers(t *testing.T) {
	t.Parallel()

	m, p := newFakeBackend(), newFakeBackend()
	p.openRecvs["orders"] = errBroken

	err := fx.New(fx.NopLogger, onTwo(m, p, queue.ProvideRunner("main"), queue.ProvideRunner("partner"),
		handleOn("main", "orders", noop), handleOn("partner", "invoices", noop), handleOn("partner", "orders", noop),
		fx.Invoke(func(runnersParams) {}))).Start(t.Context())

	require.ErrorIs(t, err, errBroken)
	assert.Equal(t, []string{"open-sender", "open-receiver:orders", "close-receiver:orders", "close-sender"},
		m.recorded())
	assert.Equal(t, []string{
		"open-sender", "open-receiver:invoices", "open-receiver:orders", "close-receiver:invoices", "close-sender",
	}, p.recorded())
}

func TestRunnerUnderKernelrun(t *testing.T) {
	t.Parallel()

	got := make(chan order, 1)
	err := kernelrun.Run(t.Context(), kernelrun.Options{StopTimeout: 10 * time.Second},
		fx.NopLogger,
		inMemory(queue.ProvideRunner("main")),
		handle("orders", func(_ context.Context, o order) error {
			got <- o

			return nil
		}),
		kernelrun.ProvideRunner("probe", func(brokers *queue.Brokers, w *queue.Worker) (kernelrun.Func, error) {
			s, err := brokers.Sender("main")
			if err != nil {
				return nil, err
			}

			return func(ctx context.Context) error {
				check := w.Check()

				for check(ctx) != nil {
					time.Sleep(time.Millisecond)
				}

				if err = s.Send(ctx, "orders", order{ID: 9}); err != nil {
					return err
				}

				select {
				case <-got:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}, nil
		}, fx.ParamTags("", queue.WorkerNameTag("main"))),
	)

	require.NoError(t, err)
}
