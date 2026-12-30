package queue_test

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/queue"
)

func TestWorkerTimeout(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	causes := make(chan error, 1)

	start(t, receiving(f, queue.Config{}, handle("orders", func(ctx context.Context, _ order) error {
		<-ctx.Done()

		causes <- context.Cause(ctx)

		return ctx.Err()
	}, queue.WithPolicy(queue.Policy{HandlerTimeout: 50 * time.Millisecond}))))

	d := newDelivery(jsonMessage(t, "m1", order{}), 1)

	f.push("orders", d)

	assert.Equal(t, settled{kind: "retry", after: queue.DefaultRetryDelay}, d.wait(t))
	require.ErrorIs(t, <-causes, queue.ErrHandlerTimeout)
	assert.Equal(t, 50*time.Millisecond+queue.SettleTimeout, f.options("orders").HandlerTimeout,
		"the backend is told the longest the worker holds a message")
}

func TestWorkerTimeoutResolution(t *testing.T) {
	t.Parallel()

	noop := func(context.Context, order) error { return nil }
	hold := queue.SettleTimeout

	f := newFakeBackend()

	start(t, receiving(f, queue.Config{},
		queue.WithSettings(queue.Settings{HandlerTimeout: 2 * time.Minute}),
		handle("renders", noop, queue.WithPolicy(queue.Policy{HandlerTimeout: 4 * time.Hour})),
		handle("orders", noop),
	))

	assert.Equal(t, 4*time.Hour+hold, f.options("renders").HandlerTimeout, "the handler's own timeout")
	assert.Equal(t, 2*time.Minute+hold, f.options("orders").HandlerTimeout, "the global timeout")

	unset := newFakeBackend()

	start(t, receiving(unset, queue.Config{}, handle("orders", noop)))

	assert.Equal(t, 30*time.Second+hold, unset.options("orders").HandlerTimeout, "no timeout set")
}

func TestWorkerLeaseRenewedThroughALongHandler(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	clock := newFakeClock()
	release := make(chan struct{})
	a := build(t, receiving(f, queue.Config{}, handle("orders", func(context.Context, order) error {
		<-release

		return nil
	}, queue.WithPolicy(queue.Policy{HandlerTimeout: time.Hour}))))

	queue.SetClock(a.Worker, clock.Now, clock.Until)
	a.run()

	d := newLeased(jsonMessage(t, "m1", order{}), clock, 60*time.Second, nil)
	base := clock.Now()

	f.push("orders", d)

	for i := range 3 {
		clock.waitForWaitersAt(t, base.Add(time.Duration(i+1)*40*time.Second), 1)
		clock.Advance(40 * time.Second)

		require.Eventually(t, func() bool { return d.renewals.Load() == int32(i+1) }, 5*time.Second, time.Millisecond)
	}

	clock.waitForWaitersAt(t, base.Add(160*time.Second), 1)
	close(release)

	assert.Equal(t, settled{kind: "ack"}, d.wait(t))
	assert.Equal(t, int32(3), d.renewals.Load(), "renewing stopped once the attempt settled")
}

func TestWorkerLeaseLost(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	clock := newFakeClock()
	m := newMeter(t)
	logs := &recorder{}
	causes := make(chan error, 1)
	a := build(t, receiving(f, queue.Config{}, m.option(), logs.option(),
		handle("orders", func(ctx context.Context, _ order) error {
			<-ctx.Done()

			causes <- context.Cause(ctx)

			return nil
		}, queue.WithPolicy(queue.Policy{HandlerTimeout: time.Hour}))))

	queue.SetClock(a.Worker, clock.Now, clock.Until)
	a.run()

	d := newLeased(jsonMessage(t, "m1", order{}), clock, 60*time.Second, func(int) error {
		return fmt.Errorf("renewing: %w", queue.ErrLeaseLost)
	})

	f.push("orders", d)
	clock.waitForWaiter(t)
	clock.Advance(40 * time.Second)

	require.ErrorIs(t, <-causes, queue.ErrLeaseLost)
	d.unsettled(t, 100*time.Millisecond)
	assert.Equal(t, int64(1), m.sum(t, "queue.lease.lost"))
	assert.Equal(t, 1, logs.count("queue message lease lost"))
}

func TestWorkerLeaseLapsesWithoutARenewal(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	clock := newFakeClock()
	causes := make(chan error, 1)
	a := build(t, receiving(f, queue.Config{}, handle("orders", func(ctx context.Context, _ order) error {
		<-ctx.Done()

		causes <- context.Cause(ctx)

		return nil
	}, queue.WithPolicy(queue.Policy{HandlerTimeout: time.Hour}))))

	queue.SetClock(a.Worker, clock.Now, clock.Until)
	a.run()

	d := newLeased(jsonMessage(t, "m1", order{}), clock, 3*time.Second, func(int) error { return errBroken })

	f.push("orders", d)
	clock.waitForWaiter(t)
	clock.Advance(2 * time.Second)

	require.Eventually(t, func() bool { return d.renewals.Load() == 1 }, 5*time.Second, time.Millisecond)

	clock.waitForWaiter(t)
	clock.Advance(time.Second)

	require.ErrorIs(t, <-causes, queue.ErrLeaseLost)
	d.unsettled(t, 100*time.Millisecond)
}

func TestWorkerSettlementLosingTheLeaseIsCounted(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	m := newMeter(t)

	start(t, receiving(f, queue.Config{}, m.option(), handle("orders", func(context.Context, order) error {
		return nil
	})))

	d := newDelivery(jsonMessage(t, "m1", order{}), 1)
	d.settleErr = fmt.Errorf("acking: %w", queue.ErrLeaseLost)

	f.push("orders", d)

	assert.Equal(t, "ack", d.wait(t).kind)
	require.Eventually(t, func() bool { return m.sum(t, "queue.lease.lost") == 1 }, 5*time.Second, time.Millisecond)
}

func TestWorkerConcurrency(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	release := make(chan struct{})

	var running, peak atomic.Int32

	start(t, receiving(f, queue.Config{Queues: map[string]queue.Limits{"orders": {Concurrency: 4}}},
		handle("orders", func(context.Context, order) error {
			n := running.Add(1)

			for {
				p := peak.Load()

				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}

			<-release
			running.Add(-1)

			return nil
		})))

	deliveries := make([]*fakeDelivery, 10)

	for i := range deliveries {
		deliveries[i] = newDelivery(jsonMessage(t, strconv.Itoa(i), order{ID: i}), 1)
		f.push("orders", deliveries[i])
	}

	require.Eventually(t, func() bool { return running.Load() == 4 }, 5*time.Second, time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	close(release)

	for _, d := range deliveries {
		assert.Equal(t, "ack", d.wait(t).kind)
	}

	assert.Equal(t, int32(4), peak.Load())
	assert.Equal(t, 4, f.options("orders").Concurrency)
}

func TestWorkerPerQueueOverride(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	failing := func(context.Context, order) error { return errBroken }

	start(t, receiving(f, queue.Config{},
		queue.WithSettings(queue.Settings{MaxAttempts: 5}),
		handle("orders", failing, queue.WithPolicy(queue.Policy{MaxAttempts: 10})),
		handle("invoices", failing)))

	assert.Equal(t, 10, f.options("orders").MaxAttempts)
	assert.Equal(t, 5, f.options("invoices").MaxAttempts)

	onOrders, onInvoices := newDelivery(jsonMessage(t, "m1", order{}), 5), newDelivery(jsonMessage(t, "m2", order{}), 5)

	f.push("orders", onOrders)
	f.push("invoices", onInvoices)

	assert.Equal(t, "retry", onOrders.wait(t).kind)
	assert.Equal(t, "dead_letter", onInvoices.wait(t).kind)
}

func TestWorkerPolicyFieldFallsBackToSettings(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()

	start(t, receiving(f, queue.Config{},
		queue.WithSettings(queue.Settings{RetryDelay: 2 * time.Second}),
		handle("orders", func(context.Context, order) error { return errBroken },
			queue.WithPolicy(queue.Policy{MaxAttempts: 10}))))

	d := newDelivery(jsonMessage(t, "m1", order{}), 1)

	f.push("orders", d)

	assert.Equal(t, settled{kind: "retry", after: 2 * time.Second}, d.wait(t), "the settings' retry delay")
	assert.Equal(t, 10, f.options("orders").MaxAttempts, "the handler's own max attempts")
}

func TestWorkerSettingsFromAConstructor(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()

	start(t, receiving(f, queue.Config{},
		fx.Provide(queue.AsSettings(func() queue.Settings {
			return queue.Settings{MaxAttempts: 7}
		})),
		handle("orders", func(context.Context, order) error { return nil })))

	assert.Equal(t, 7, f.options("orders").MaxAttempts)
}

func TestWorkerUndeclaredQueueEntry(t *testing.T) {
	t.Parallel()

	noop := func(context.Context, order) error { return nil }

	for name, opts := range map[string][]fx.Option{
		"with the runner":    {queue.ProvideRunner()},
		"without the runner": nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFakeBackend()
			app := fx.New(fx.NopLogger,
				on(f, queue.Config{Queues: map[string]queue.Limits{"oders": {Concurrency: 2}}}, opts...),
				handle("orders", noop),
			)

			require.ErrorIs(t, app.Err(), queue.ErrUndeclared, "the app fails while it's built")
			assert.Contains(t, app.Err().Error(), "queues.oders")
			assert.Contains(t, app.Err().Error(), "handled: orders")
			assert.Empty(t, f.recorded(), "nothing starts")
		})
	}
}

func TestWorkerEntryForAQueueOnlySentTo(t *testing.T) {
	t.Parallel()

	err := buildErr(t, on(newFakeBackend(), queue.Config{Queues: map[string]queue.Limits{"invoices": {}}},
		queue.DeclareQueue("invoices"),
		handle("orders", func(context.Context, order) error { return nil })))

	require.ErrorIs(t, err, queue.ErrUndeclared)
	assert.Contains(t, err.Error(), "queues.invoices")
}

func TestWorkerPolicyUnsupported(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	f.openRecvs["renders"] = fmt.Errorf("%w: handler timeout 13h beyond 12h", queue.ErrPolicyUnsupported)
	err := buildErr(t, receiving(
		f,
		queue.Config{},
		handle("orders", func(context.Context, order) error { return nil }),
		handle(
			"renders",
			func(context.Context, order) error { return nil },
			queue.WithPolicy(queue.Policy{HandlerTimeout: 13 * time.Hour}),
		),
	))

	require.ErrorIs(t, err, queue.ErrPolicyUnsupported)
	assert.Contains(t, err.Error(), `"renders"`)
	assert.Equal(t, []string{
		"open-sender", "open-receiver:orders", "open-receiver:renders", "close-receiver:orders", "close-sender",
	}, f.recorded(), "what opened is closed again")
}

func TestWorkerPolicyBeyondTheBrokersDeliveryLimit(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	f.deliveryLimit = 10
	err := buildErr(t, receiving(
		f,
		queue.Config{},
		handle("orders", func(context.Context, order) error { return nil }),
		handle(
			"renders",
			func(context.Context, order) error { return nil },
			queue.WithPolicy(queue.Policy{MaxAttempts: 20}),
		),
	))

	require.ErrorIs(t, err, queue.ErrPolicyUnsupported)
	assert.Contains(t, err.Error(), `"renders"`)
	assert.NotContains(t, err.Error(), `"orders"`, "orders' default of 5 attempts fits")
}

func TestWorkerCheck(t *testing.T) {
	t.Parallel()

	a := build(t, receiving(newFakeBackend(), queue.Config{},
		handle("orders", func(context.Context, order) error { return nil })))
	check := a.Worker.Check()

	require.ErrorIs(t, check(t.Context()), queue.ErrNotServing, "before the runner serves")

	a.run()

	require.Eventually(t, func() bool { return check(t.Context()) == nil }, 5*time.Second, time.Millisecond)

	a.stopRunning()

	require.ErrorIs(t, check(t.Context()), queue.ErrNotServing, "once it stops")
}

func TestWorkerReceiveFailuresAreLoggedOnceAndRetried(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	logs := &recorder{}

	f.receiveFailures.Store(3)

	start(t, receiving(f, queue.Config{}, logs.option(),
		handle("orders", func(context.Context, order) error { return nil })))

	d := newDelivery(jsonMessage(t, "m1", order{}), 1)

	f.push("orders", d)

	assert.Equal(t, "ack", d.wait(t).kind)
	assert.Equal(t, 1, logs.count("queue receive failing"))
}

// stopping builds an app on f with the runner, a stop timeout of SettleTimeout plus margin and a hook that
// records into stopped when it stops, appended before the runner's hooks so it runs after them.
func stopping(t *testing.T, backend fx.Option, margin time.Duration, stopped *atomic.Bool, opts ...fx.Option) *app {
	t.Helper()

	return build(t, fx.StopTimeout(queue.SettleTimeout+margin), backend,
		fx.Invoke(func(lc fx.Lifecycle) {
			lc.Append(fx.Hook{OnStop: func(context.Context) error {
				stopped.Store(true)

				return nil
			}})
		}),
		fx.Options(opts...))
}

func TestWorkerStopLetsAQuickHandlerFinish(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	started := make(chan struct{}, 2)

	var calls atomic.Int32

	a := build(t, fx.StopTimeout(10*time.Second), receiving(f, queue.Config{},
		handle("orders", func(context.Context, order) error {
			calls.Add(1)

			started <- struct{}{}

			time.Sleep(100 * time.Millisecond)

			return nil
		})))

	a.run()

	d := newDelivery(jsonMessage(t, "m1", order{}), 1)

	f.push("orders", d)
	<-started
	a.stopRunning()

	late := newDelivery(jsonMessage(t, "m2", order{}), 1)

	f.push("orders", late)
	a.stop()

	assert.Equal(t, settled{kind: "ack"}, d.wait(t))
	late.unsettled(t, 50*time.Millisecond)
	assert.Equal(t, int32(1), calls.Load(), "no new message is taken")
}

func TestWorkerStopHandsBackALongHandler(t *testing.T) {
	t.Parallel()

	var (
		m       queue.Memory
		stopped atomic.Bool
	)

	started := make(chan struct{})
	a := stopping(t, onMemory(&m), 300*time.Millisecond, &stopped,
		handle("renders", func(ctx context.Context, _ order) error {
			close(started)
			<-ctx.Done()

			return ctx.Err()
		}, queue.WithPolicy(queue.Policy{HandlerTimeout: time.Hour})))

	a.run()

	s, err := m.OpenSender(t.Context())

	require.NoError(t, err)
	require.NoError(t, s.Send(t.Context(), "renders", jsonMessage(t, "m1", order{})))

	<-started

	began := time.Now()

	a.stop()

	assert.Less(t, time.Since(began), queue.SettleTimeout, "cut off at the settle margin, not the deadline")
	assert.True(t, stopped.Load(), "the app's later stop steps still ran")

	r, err := m.OpenReceiver(t.Context(), "renders", queue.ReceiveOptions{})

	require.NoError(t, err)

	d := receive(t, r)

	assert.Equal(t, "m1", d.Message().ID)
	assert.Equal(t, 1, d.Attempt(), "the cut-off attempt doesn't count")
}

func TestWorkerStopAcksAHandlerReturningNil(t *testing.T) {
	t.Parallel()

	var stopped atomic.Bool

	f := newFakeBackend()
	started := make(chan struct{})
	a := stopping(t, receiving(f, queue.Config{}), 300*time.Millisecond, &stopped,
		handle("orders", func(ctx context.Context, _ order) error {
			close(started)
			<-ctx.Done()

			return nil
		}, queue.WithPolicy(queue.Policy{HandlerTimeout: time.Hour})))

	a.run()

	d := newDelivery(jsonMessage(t, "m1", order{}), 2)

	f.push("orders", d)
	<-started
	a.stop()

	assert.Equal(t, settled{kind: "ack"}, d.wait(t))
	assert.True(t, stopped.Load())
}

func TestWorkerStopReleasesAFailedCutOffAttempt(t *testing.T) {
	t.Parallel()

	var stopped atomic.Bool

	f := newFakeBackend()
	started := make(chan struct{})
	a := stopping(t, receiving(f, queue.Config{}), 300*time.Millisecond, &stopped,
		handle("orders", func(ctx context.Context, _ order) error {
			close(started)
			<-ctx.Done()

			return ctx.Err()
		}, queue.WithPolicy(queue.Policy{HandlerTimeout: time.Hour})))

	a.run()

	d := newDelivery(jsonMessage(t, "m1", order{}), 2)

	f.push("orders", d)
	<-started
	a.stop()

	assert.Equal(t, settled{kind: "release"}, d.wait(t))
	assert.Equal(t, []string{
		"open-sender", "open-receiver:orders", "close-receiver:orders", "close-sender",
	}, f.recorded())
}

func TestWorkerByHand(t *testing.T) {
	t.Parallel()

	var m queue.Memory

	got := make(chan order, 1)
	w, err := queue.NewWorker(queue.Settings{}, queue.WorkerParams{
		Config:  queue.Config{Mode: memMode},
		Backend: &m,
		Handlers: []queue.Handler{queue.NewHandler("orders", func(_ context.Context, o order) error {
			got <- o

			return nil
		})},
	})

	require.NoError(t, err)
	require.ErrorIs(t, w.Serve(t.Context()), queue.ErrNotServing)
	require.NoError(t, w.Start(t.Context()))

	ctx, cancel := context.WithCancel(t.Context())

	var wg sync.WaitGroup

	wg.Go(func() { assert.NoError(t, w.Serve(ctx)) })

	s, err := m.OpenSender(t.Context())

	require.NoError(t, err)
	require.NoError(t, s.Send(t.Context(), "orders", jsonMessage(t, "m1", order{ID: 5})))
	assert.Equal(t, order{ID: 5}, <-got)

	cancel()
	wg.Wait()

	require.NoError(t, w.Stop(t.Context()))
}

func TestHandlerProvidedStraightIntoTheGroupIsHandled(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	got := make(chan order, 1)
	direct := fx.Provide(fx.Annotate(func() queue.Handler {
		return queue.NewHandler("emails", func(_ context.Context, o order) error {
			got <- o

			return nil
		})
	}, fx.ResultTags(queue.HandlerGroup)))

	a := start(t, receiving(f, queue.Config{Queues: map[string]queue.Limits{"emails": {Concurrency: 4}}}, direct))

	require.NoError(t, a.Sender.Send(t.Context(), "emails", order{ID: 7}), "its queue is one the app sends to")
	assert.Equal(t, 4, f.options("emails").Concurrency, "the Worker runs it with its queues entry")

	f.push("emails", newDelivery(jsonMessage(t, "m1", order{ID: 7}), 1))

	select {
	case o := <-got:
		assert.Equal(t, 7, o.ID)
	case <-time.After(5 * time.Second):
		require.Fail(t, "the handler never ran")
	}
}

func TestHandlerProvidedStraightIntoTheGroupMaySend(t *testing.T) {
	t.Parallel()

	followUp := func(send func(context.Context, string, any, ...queue.SendOption) error) queue.Handler {
		return queue.NewHandler("emails", func(ctx context.Context, o order) error { return send(ctx, "receipts", o) })
	}

	for name, constructor := range map[string]any{
		"through Sender":   func(s queue.Sender) queue.Handler { return followUp(s.Send) },
		"through Producer": func(p *queue.Producer) queue.Handler { return followUp(p.Send) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFakeBackend()
			a := start(t, receiving(f, queue.Config{}, queue.DeclareQueue("receipts"),
				fx.Provide(fx.Annotate(constructor, fx.ResultTags(queue.HandlerGroup)))))
			d := newDelivery(jsonMessage(t, "m1", order{ID: 7}), 1)

			f.push("emails", d)

			assert.Equal(t, settled{kind: "ack"}, d.wait(t))
			require.NoError(t, a.Sender.Send(t.Context(), "emails", order{ID: 8}), "its queue is one the app sends to")

			sent := f.sends()

			require.Len(t, sent, 2)
			assert.Equal(t, "receipts", sent[0].name)
			assert.Equal(t, "emails", sent[1].name)

			err := a.Sender.Send(t.Context(), "nowhere", order{})

			require.ErrorIs(t, err, queue.ErrUndeclared)
			assert.ErrorContains(t, err, "declared: emails, receipts")
		})
	}
}

func TestQueueOfAHandlerInTheGroupIsDeclaredWheneverTheProducerIsBuilt(t *testing.T) {
	t.Parallel()

	direct := fx.Provide(fx.Annotate(func() queue.Handler {
		return queue.NewHandler("emails", func(context.Context, order) error { return nil })
	}, fx.ResultTags(queue.HandlerGroup)))

	// fx runs the modules' invokes in the order they're listed, so the first app builds the Producer before Module reads
	// the group, and the second after.
	for name, list := range map[string]func(module, sends fx.Option) fx.Option{
		"before Module reads the group": func(module, sends fx.Option) fx.Option { return fx.Options(sends, module) },
		"after it":                      func(module, sends fx.Option) fx.Option { return fx.Options(module, sends) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var sender queue.Sender

			module := on(newFakeBackend(), queue.Config{}, direct)
			app := fxtest.New(t, fx.NopLogger, list(module, fx.Module("sends", fx.Populate(&sender))))

			app.RequireStart()
			defer app.RequireStop()

			require.NoError(t, sender.Send(t.Context(), "emails", order{ID: 1}))
		})
	}
}

func TestHandlerProvidedStraightIntoTheGroupOpensNothing(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	app := fxtest.New(t, fx.NopLogger, on(f, queue.Config{}, fx.Provide(fx.Annotate(func() queue.Handler {
		return queue.NewHandler("emails", func(context.Context, order) error { return nil })
	}, fx.ResultTags(queue.HandlerGroup)))))

	app.RequireStart()
	app.RequireStop()

	assert.Empty(t, f.recorded(), "a command that injects no Producer opens no sender")
}

func TestHandlerProvidedStraightIntoTheGroupOnAMalformedQueue(t *testing.T) {
	t.Parallel()

	app := fx.New(fx.NopLogger,
		on(newFakeBackend(), queue.Config{}),
		fx.Provide(fx.Annotate(func() queue.Handler {
			return queue.NewHandler("Emails", func(context.Context, order) error { return nil })
		}, fx.ResultTags(queue.HandlerGroup))),
	)

	require.ErrorIs(t, app.Err(), queue.ErrInvalidQueue, "the app fails while it's built, without the Worker")
	assert.ErrorContains(t, app.Err(), `"Emails"`)
}

func TestProvideHandlerConstructorIsBuiltOnlyWithTheWorker(t *testing.T) {
	t.Parallel()

	var (
		built  atomic.Int32
		sender queue.Sender
	)

	f := newFakeBackend()
	app := fxtest.New(t, fx.NopLogger,
		on(f, queue.Config{Queues: map[string]queue.Limits{"orders": {Concurrency: 2}}},
			queue.ProvideHandler[order]("orders", func() func(context.Context, order) error {
				built.Add(1)

				return func(context.Context, order) error { return nil }
			}),
		),
		fx.Populate(&sender),
	)

	app.RequireStart()
	defer app.RequireStop()

	require.NoError(t, sender.Send(t.Context(), "orders", order{ID: 1}), "its queue is one the app sends to")
	assert.Zero(t, built.Load(), "a graph that never builds the Worker never builds the constructor")
}

func TestWorkerByHandUndeclaredQueueEntry(t *testing.T) {
	t.Parallel()

	_, err := queue.NewWorker(queue.Settings{}, queue.WorkerParams{
		Config:  queue.Config{Mode: fakeMode, Queues: map[string]queue.Limits{"oders": {}}},
		Backend: newFakeBackend(),
	})

	require.ErrorIs(t, err, queue.ErrUndeclared)
	assert.Contains(t, err.Error(), "queues.oders")
	assert.ErrorContains(t, err, "none handled", "an empty list is named, not left blank")
}

func TestWorkerChecksSettingsAndPolicies(t *testing.T) {
	t.Parallel()

	noop := func(context.Context, order) error { return nil }

	_, err := queue.NewWorker(queue.Settings{MaxAttempts: -1}, queue.WorkerParams{
		Backend:  newFakeBackend(),
		Handlers: []queue.Handler{queue.NewHandler("orders", noop)},
	})

	require.ErrorContains(t, err, "Settings.Policy.MaxAttempts")

	_, err = queue.NewWorker(queue.Settings{}, queue.WorkerParams{
		Backend: newFakeBackend(),
		Handlers: []queue.Handler{
			queue.NewHandler("orders", noop, queue.WithPolicy(queue.Policy{OnExhausted: "requeue"})),
		},
	})

	require.ErrorContains(t, err, `queue "orders"`)
	require.ErrorContains(t, err, "Policy.OnExhausted")

	err = buildErr(t, receiving(newFakeBackend(), queue.Config{},
		queue.WithSettings(queue.Settings{RetryDelay: -time.Second}),
		handle("orders", noop)))

	require.ErrorContains(t, err, "Settings.Policy.RetryDelay", "the Module's Worker checks the settings it's given")
}

func TestWorkerCountsAttempts(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	m := newMeter(t)

	start(t, receiving(f, queue.Config{}, m.option(), handle("orders", func(context.Context, order) error {
		return errBroken
	})))

	d := newDelivery(jsonMessage(t, "m1", order{}), 1)

	f.push("orders", d)
	d.wait(t)

	dest := attribute.String("messaging.destination.name", "orders")

	require.Eventually(t, func() bool { return m.processed(t, dest) == 1 }, 5*time.Second, time.Millisecond)
	assert.Equal(t, int64(1), m.sum(t, "messaging.client.consumed.messages", dest))
	assert.Equal(t, uint64(1), m.processed(t, dest, attribute.String("error.type", "*errors.errorString")))
}

func TestWorkerLeaseLostAfterTheTimeoutSettlesNothing(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	clock := newFakeClock()
	m := newMeter(t)
	timedOut, release := make(chan struct{}), make(chan struct{})
	a := build(t, receiving(f, queue.Config{}, m.option(), handle("orders", func(ctx context.Context, _ order) error {
		<-ctx.Done()
		close(timedOut)
		<-release

		return errBroken
	}, queue.WithPolicy(queue.Policy{HandlerTimeout: 50 * time.Millisecond}))))

	queue.SetClock(a.Worker, clock.Now, clock.Until)
	a.run()

	// The renewal falls due within SettleTimeout of the timeout, so it still runs on the attempt's behalf.
	d := newLeased(jsonMessage(t, "m1", order{}), clock, 6*time.Second, func(int) error {
		return fmt.Errorf("renewing: %w", queue.ErrLeaseLost)
	})

	f.push("orders", d)
	clock.waitForWaiter(t)
	<-timedOut
	clock.Advance(4 * time.Second)

	require.Eventually(t, func() bool { return m.sum(t, "queue.lease.lost") == 1 }, 5*time.Second, time.Millisecond)

	close(release)

	d.unsettled(t, 200*time.Millisecond)
	assert.Equal(t, int64(1), m.sum(t, "queue.lease.lost"), "counted once")
}

// lateLost is a leased delivery whose first renewal signals renewing, then reports the lease lost once returned
// closes.
type lateLost struct {
	*leasedDelivery

	renewing chan<- struct{}
	returned <-chan struct{}
}

// Renew signals it's under way, waits for the handler to be returning, then reports the lease lost.
func (d lateLost) Renew(context.Context) (time.Time, error) {
	close(d.renewing)
	<-d.returned
	d.renewals.Add(1)

	return time.Time{}, fmt.Errorf("renewing: %w", queue.ErrLeaseLost)
}

func TestWorkerLeaseLostAsTheHandlerReturnsSettlesNothing(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	clock := newFakeClock()
	renewing, returned := make(chan struct{}), make(chan struct{})
	a := build(t, receiving(f, queue.Config{}, handle("orders", func(context.Context, order) error {
		<-renewing
		close(returned)

		return nil
	}, queue.WithPolicy(queue.Policy{HandlerTimeout: time.Hour}))))

	queue.SetClock(a.Worker, clock.Now, clock.Until)
	a.run()

	d := lateLost{
		leasedDelivery: newLeased(jsonMessage(t, "m1", order{}), clock, 60*time.Second, nil),
		renewing:       renewing,
		returned:       returned,
	}

	f.push("orders", d)
	clock.waitForWaiter(t)
	clock.Advance(40 * time.Second)

	d.unsettled(t, 200*time.Millisecond)
	assert.Equal(t, int32(1), d.renewals.Load())
}

// blockingAck is a delivery whose Ack waits for its context to end, as a publish blocked by the broker would.
type blockingAck struct {
	*fakeDelivery
}

// Ack waits for ctx to end and records it.
func (d blockingAck) Ack(ctx context.Context) error {
	<-ctx.Done()

	return d.fakeDelivery.Ack(ctx)
}

func TestWorkerHangingSettlementIsBounded(t *testing.T) {
	t.Parallel()

	var stopped atomic.Bool

	f := newFakeBackend()
	handled := make(chan struct{})
	a := stopping(t, receiving(f, queue.Config{}), 2*time.Second, &stopped,
		handle("orders", func(context.Context, order) error {
			close(handled)

			return nil
		}))

	a.run()

	d := blockingAck{newDelivery(jsonMessage(t, "m1", order{}), 1)}

	f.push("orders", d)
	<-handled
	a.stop()

	assert.Equal(t, "ack", d.wait(t).kind)
	assert.True(t, stopped.Load(), "the app's later stop steps still ran")
}

func TestWorkerSettlementBoundedOutsideStop(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	a := build(t, receiving(f, queue.Config{}, handle("orders", func(context.Context, order) error { return nil })))

	a.run()

	d := blockingAck{newDelivery(jsonMessage(t, "m1", order{}), 1)}
	began := time.Now()

	f.push("orders", d)

	select {
	case <-d.settled:
		assert.GreaterOrEqual(t, time.Since(began), queue.SettleTimeout)
	case <-time.After(queue.SettleTimeout + 5*time.Second):
		require.FailNow(t, "the settlement was never cut off")
	}
}

// ctxLeased renews only while its context is live, as a network call would.
type ctxLeased struct {
	*leasedDelivery
}

// Renew fails with ctx's error once it has ended.
func (d ctxLeased) Renew(ctx context.Context) (time.Time, error) {
	if err := ctx.Err(); err != nil {
		d.renewals.Add(1)

		return time.Time{}, err
	}

	return d.leasedDelivery.Renew(ctx)
}

func TestWorkerRenewsWhileACutOffHandlerWindsDown(t *testing.T) {
	t.Parallel()

	var stopped atomic.Bool

	f := newFakeBackend()
	clock := newFakeClock()
	m := newMeter(t)
	cut, finish := make(chan struct{}), make(chan struct{})
	a := stopping(t, receiving(f, queue.Config{}, m.option()), 300*time.Millisecond, &stopped,
		handle("orders", func(ctx context.Context, _ order) error {
			<-ctx.Done()
			close(cut)
			<-finish

			return ctx.Err()
		}, queue.WithPolicy(queue.Policy{HandlerTimeout: time.Hour})))

	queue.SetClock(a.Worker, clock.Now, clock.Until)
	a.run()

	d := ctxLeased{newLeased(jsonMessage(t, "m1", order{}), clock, 6*time.Second, nil)}

	f.push("orders", d)
	clock.waitForWaiter(t)

	stoppedApp := make(chan struct{})

	go func() {
		a.stop()
		close(stoppedApp)
	}()

	<-cut

	// The renewal falls due within SettleTimeout of the cut-off, on the cut-off attempt's behalf.
	clock.Advance(4 * time.Second)

	require.Eventually(t, func() bool { return d.renewals.Load() == 1 }, 5*time.Second, time.Millisecond)

	// The lock it first had lapses, but the renewal extended it.
	clock.Advance(2 * time.Second)
	time.Sleep(50 * time.Millisecond)
	close(finish)

	assert.Equal(t, "release", d.wait(t).kind)
	<-stoppedApp
	assert.Equal(t, int64(0), m.sum(t, "queue.lease.lost"), "the lock was kept while the handler wound down")
	assert.True(t, stopped.Load())
}

func TestWorkerStopLeavesAHandlerIgnoringCancellationBehind(t *testing.T) {
	t.Parallel()

	var stopped atomic.Bool

	f := newFakeBackend()
	clock := newFakeClock()
	m := newMeter(t)
	logs := &recorder{}
	started, unblock := make(chan struct{}), make(chan struct{})
	a := stopping(t, receiving(f, queue.Config{}, m.option(), logs.option()), 300*time.Millisecond, &stopped,
		handle("orders", func(context.Context, order) error {
			close(started)
			<-unblock

			return nil
		}, queue.WithPolicy(queue.Policy{HandlerTimeout: time.Hour})))

	t.Cleanup(func() { close(unblock) })
	queue.SetClock(a.Worker, clock.Now, clock.Until)
	a.run()

	d := ctxLeased{newLeased(jsonMessage(t, "m1", order{}), clock, time.Hour, nil)}

	f.push("orders", d)
	<-started

	began := time.Now()

	a.stop()

	assert.Less(
		t,
		time.Since(began),
		queue.SettleTimeout+300*time.Millisecond,
		"Stop returned within its context",
	)
	assert.True(t, stopped.Load(), "the app's later stop steps still ran")
	assert.Equal(t, 1, logs.count("queue attempt still running after stop"))

	id, _ := logs.attr("queue attempt still running after stop", "id")

	assert.Equal(t, "m1", id)

	// Renewing ended quietly when Stop gave up, so the lock lapsing afterwards isn't counted as lost.
	clock.Advance(2 * time.Hour)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, int64(0), m.sum(t, "queue.lease.lost"))
}

// hangingRenew is a leased delivery whose Renew blocks until its context ends, as one on a silently dead connection.
type hangingRenew struct {
	*leasedDelivery
}

// Renew counts the call and waits for ctx to end.
func (d hangingRenew) Renew(ctx context.Context) (time.Time, error) {
	d.renewals.Add(1)
	<-ctx.Done()

	return time.Time{}, ctx.Err()
}

func TestWorkerHangingRenewalLosesTheLeaseAtExpiry(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	clock := newFakeClock()
	m := newMeter(t)
	causes := make(chan error, 1)
	a := build(t, receiving(f, queue.Config{}, m.option(), handle("orders", func(ctx context.Context, _ order) error {
		<-ctx.Done()

		causes <- context.Cause(ctx)

		return nil
	}, queue.WithPolicy(queue.Policy{HandlerTimeout: time.Hour}))))

	queue.SetClock(a.Worker, clock.Now, clock.Until)
	a.run()

	d := hangingRenew{newLeased(jsonMessage(t, "m1", order{}), clock, 60*time.Second, nil)}

	f.push("orders", d)
	clock.waitForWaiter(t)
	clock.Advance(40 * time.Second)

	require.Eventually(t, func() bool { return d.renewals.Load() == 1 }, 5*time.Second, time.Millisecond)

	clock.waitForWaiter(t)
	clock.Advance(20 * time.Second)

	require.ErrorIs(t, <-causes, queue.ErrLeaseLost)
	d.unsettled(t, 100*time.Millisecond)
	assert.Equal(t, int64(1), m.sum(t, "queue.lease.lost"))
}

func TestWorkerStopsRenewingAStuckHandlerAfterItsTimeout(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	clock := newFakeClock()
	m := newMeter(t)
	timedOut, unblock := make(chan struct{}), make(chan struct{})
	a := build(t, receiving(f, queue.Config{}, m.option(), handle("orders", func(ctx context.Context, _ order) error {
		go func() {
			<-ctx.Done()
			close(timedOut)
		}()

		<-unblock

		return nil
	}, queue.WithPolicy(queue.Policy{HandlerTimeout: 50 * time.Millisecond}))))

	queue.SetClock(a.Worker, clock.Now, clock.Until)
	a.run()

	d := newLeased(jsonMessage(t, "m1", order{}), clock, 60*time.Second, nil)

	f.push("orders", d)
	<-timedOut
	clock.waitForWaiter(t)

	// SettleTimeout after the timeout, renewing stops; the lock then lapses at its expiry.
	clock.Advance(queue.SettleTimeout)
	time.Sleep(20 * time.Millisecond)
	clock.Advance(60 * time.Second)

	require.Eventually(t, func() bool { return m.sum(t, "queue.lease.lost") == 1 }, 5*time.Second, time.Millisecond)

	close(unblock)

	d.unsettled(t, 100*time.Millisecond)
	assert.Equal(t, int32(0), d.renewals.Load(), "no renewal for a handler stuck past its timeout")
}

// stuckRenew is a leased delivery whose Renew signals renewing, then ignores its context until unblock closes.
type stuckRenew struct {
	*leasedDelivery

	renewing chan<- struct{}
	unblock  <-chan struct{}
}

// Renew signals it's under way and waits for unblock, whatever its context says.
func (d stuckRenew) Renew(context.Context) (time.Time, error) {
	d.renewals.Add(1)
	close(d.renewing)
	<-d.unblock

	return d.clock.Now().Add(d.lock), nil
}

func TestWorkerLeaseLapsingAsTheHandlerReturnsSettlesNothing(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	clock := newFakeClock()
	m := newMeter(t)
	renewing, unblock := make(chan struct{}), make(chan struct{})
	a := build(t, receiving(f, queue.Config{}, m.option(), handle("orders", func(context.Context, order) error {
		<-renewing

		return nil
	}, queue.WithPolicy(queue.Policy{HandlerTimeout: time.Hour}))))

	t.Cleanup(func() { close(unblock) })
	queue.SetClock(a.Worker, clock.Now, clock.Until)
	a.run()

	d := stuckRenew{
		leasedDelivery: newLeased(jsonMessage(t, "m1", order{}), clock, 60*time.Second, nil),
		renewing:       renewing,
		unblock:        unblock,
	}
	expiry := d.Expiry()

	f.push("orders", d)
	clock.waitForWaiter(t)
	clock.Advance(40 * time.Second)

	// The handler has returned and the worker waits on the stuck renewal until the lease lapses.
	clock.waitForWaitersAt(t, expiry, 2)
	clock.Advance(20 * time.Second)

	require.Eventually(t, func() bool { return m.sum(t, "queue.lease.lost") == 1 }, 5*time.Second, time.Millisecond)
	d.unsettled(t, 100*time.Millisecond)
}

// ctxRelease is a delivery recording whether the context its Release got had already ended.
type ctxRelease struct {
	*fakeDelivery

	releaseErr chan error
}

// Release records ctx's error and the release.
func (d ctxRelease) Release(ctx context.Context) error {
	d.releaseErr <- ctx.Err()

	return d.fakeDelivery.Release(ctx)
}

func TestWorkerStopWithoutADeadlineStillReleases(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	started := make(chan struct{})
	w, err := queue.NewWorker(queue.Settings{}, queue.WorkerParams{
		Config:  queue.Config{Mode: fakeMode},
		Backend: f,
		Handlers: []queue.Handler{queue.NewHandler("orders", func(ctx context.Context, _ order) error {
			close(started)
			<-ctx.Done()

			return ctx.Err()
		}, queue.WithPolicy(queue.Policy{HandlerTimeout: time.Hour}))},
	})

	require.NoError(t, err)
	require.NoError(t, w.Start(t.Context()))

	serveCtx, cancelServe := context.WithCancel(t.Context())

	var wg sync.WaitGroup

	wg.Go(func() { assert.NoError(t, w.Serve(serveCtx)) })

	d := ctxRelease{fakeDelivery: newDelivery(jsonMessage(t, "m1", order{}), 1), releaseErr: make(chan error, 1)}

	f.push("orders", d)
	<-started
	cancelServe()
	wg.Wait()

	stopCtx, cancelStop := context.WithCancel(t.Context())

	cancelStop()

	require.NoError(t, w.Stop(stopCtx))
	require.NoError(t, <-d.releaseErr, "the release got a live context though Stop's had ended")
	assert.Equal(t, "release", d.wait(t).kind)
}

func TestWorkerStopDeadLettersARequestedDeadLetterDuringWindDown(t *testing.T) {
	t.Parallel()

	var stopped atomic.Bool

	f := newFakeBackend()
	started := make(chan struct{})
	a := stopping(t, receiving(f, queue.Config{}), 300*time.Millisecond, &stopped,
		handle("orders", func(ctx context.Context, _ order) error {
			close(started)
			<-ctx.Done()

			return fmt.Errorf("poison: %w", queue.ErrDeadLetter)
		}, queue.WithPolicy(queue.Policy{HandlerTimeout: time.Hour})))

	a.run()

	d := newDelivery(jsonMessage(t, "m1", order{}), 1)

	f.push("orders", d)
	<-started
	a.stop()

	assert.Equal(t, "dead_letter", d.wait(t).kind)
}

func TestWorkerLeaseLostDuringStopWindDownSettlesNothing(t *testing.T) {
	t.Parallel()

	var stopped atomic.Bool

	f := newFakeBackend()
	clock := newFakeClock()
	m := newMeter(t)
	cut, finish := make(chan struct{}), make(chan struct{})
	a := stopping(t, receiving(f, queue.Config{}, m.option()), 300*time.Millisecond, &stopped,
		handle("orders", func(ctx context.Context, _ order) error {
			<-ctx.Done()
			close(cut)
			<-finish

			return ctx.Err()
		}, queue.WithPolicy(queue.Policy{HandlerTimeout: time.Hour})))

	queue.SetClock(a.Worker, clock.Now, clock.Until)
	a.run()

	d := newLeased(jsonMessage(t, "m1", order{}), clock, 6*time.Second, func(int) error { return queue.ErrLeaseLost })

	f.push("orders", d)
	clock.waitForWaiter(t)

	stoppedApp := make(chan struct{})

	go func() {
		a.stop()
		close(stoppedApp)
	}()

	<-cut
	clock.Advance(4 * time.Second)

	require.Eventually(t, func() bool { return m.sum(t, "queue.lease.lost") == 1 }, 5*time.Second, time.Millisecond)

	close(finish)

	d.unsettled(t, 300*time.Millisecond)
	<-stoppedApp
	assert.Equal(t, int64(1), m.sum(t, "queue.lease.lost"))
}

func TestWorkerStopWithoutADeadlineClosesOnALiveContext(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	f.closeNeedsLiveContext = true
	w, err := queue.NewWorker(queue.Settings{}, queue.WorkerParams{
		Config:   queue.Config{Mode: fakeMode},
		Backend:  f,
		Handlers: []queue.Handler{queue.NewHandler("orders", func(context.Context, order) error { return nil })},
	})

	require.NoError(t, err)
	require.NoError(t, w.Start(t.Context()))

	ctx, cancel := context.WithCancel(t.Context())

	cancel()

	require.NoError(t, w.Stop(ctx))
	assert.Equal(t, []string{"open-receiver:orders", "close-receiver:orders"}, f.recorded())
}

func TestWorkerStopLeavesTimeWhenClosingHangs(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		stopTimeout time.Duration
		stuck       bool

		// want is how long Stop takes.
		want time.Duration
	}{
		"nothing in flight":                      {stopTimeout: 15 * time.Second, want: 5 * time.Second},
		"a short stop":                           {stopTimeout: 4 * time.Second, want: 3 * time.Second},
		"an attempt that ignores its cancelling": {stopTimeout: 15 * time.Second, stuck: true, want: 14750 * time.Millisecond},
		"a stop too short for its usual reserve": {stopTimeout: time.Second, want: 500 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				f := newFakeBackend()
				f.closeHangs = true

				unblock := make(chan struct{})
				defer close(unblock)

				handler := func(context.Context, order) error {
					<-unblock

					return nil
				}

				w, err := queue.NewWorker(queue.Settings{}, queue.WorkerParams{
					Config:  queue.Config{Mode: fakeMode},
					Backend: f,
					Handlers: []queue.Handler{
						queue.NewHandler("orders", handler),
						queue.NewHandler("renders", handler),
					},
				})
				require.NoError(t, err)
				require.NoError(t, w.Start(t.Context()))

				ctx, cancel := context.WithCancel(t.Context())
				served := make(chan error, 1)

				go func() { served <- w.Serve(ctx) }()

				if tt.stuck {
					f.push("orders", newDelivery(jsonMessage(t, "m1", order{}), 1))
				}

				synctest.Wait()
				cancel()
				require.NoError(t, <-served)

				stopCtx, stop := context.WithTimeout(t.Context(), tt.stopTimeout)
				defer stop()

				began := time.Now()
				err = w.Stop(stopCtx)

				assert.Equal(t, tt.want, time.Since(began), "Stop returned, leaving the rest to the later stop steps")
				require.ErrorIs(t, err, context.DeadlineExceeded)
				require.ErrorContains(t, err, `"orders"`)
				require.ErrorContains(t, err, `"renders"`)
			})
		})
	}
}

func TestWorkerPanicDuringStopIsLoggedWithItsStack(t *testing.T) {
	t.Parallel()

	var stopped atomic.Bool

	f := newFakeBackend()
	logs := &recorder{}
	started := make(chan struct{})
	a := stopping(t, receiving(f, queue.Config{}, logs.option()), 300*time.Millisecond, &stopped,
		handle("orders", func(ctx context.Context, _ order) error {
			close(started)
			<-ctx.Done()

			panic("boom while stopping")
		}, queue.WithPolicy(queue.Policy{HandlerTimeout: time.Hour})))

	a.run()

	d := newDelivery(jsonMessage(t, "m1", order{}), 1)

	f.push("orders", d)
	<-started
	a.stop()

	assert.Equal(t, "release", d.wait(t).kind)

	stack, ok := logs.attr("queue handler panicked", "stack")

	require.True(t, ok)
	assert.Contains(t, stack, "panic")
}

func TestWorkerFailedSettlementIsNotCountedAsDone(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	m := newMeter(t)
	logs := &recorder{}

	start(
		t,
		receiving(f, queue.Config{}, m.option(), logs.option(), handle("orders", func(context.Context, order) error {
			return errBroken
		})),
	)

	d := newDelivery(jsonMessage(t, "m1", order{}), 1)
	d.settleErr = fmt.Errorf("retrying: %w", queue.ErrLeaseLost)

	f.push("orders", d)

	assert.Equal(t, "retry", d.wait(t).kind)
	require.Eventually(t, func() bool { return m.processed(t) == 1 }, 5*time.Second, time.Millisecond)
	assert.Equal(t, int64(0), m.sum(t, "queue.retried.messages"), "a failed retry isn't counted as one")
	assert.Equal(t, int64(1), m.sum(t, "queue.lease.lost"))
	assert.Equal(t, 0, logs.count("queue message retried"))
	assert.Equal(t, 1, logs.count("settling queue message"))
}

func TestWorkerReceiveFailuresLogOncePerQueueWhateverTheConcurrency(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	logs := &recorder{}

	f.receiveFailures.Store(8)

	start(t, receiving(f, queue.Config{Queues: map[string]queue.Limits{"orders": {Concurrency: 4}}}, logs.option(),
		handle("orders", func(context.Context, order) error { return nil })))

	d := newDelivery(jsonMessage(t, "m1", order{}), 1)

	f.push("orders", d)

	assert.Equal(t, "ack", d.wait(t).kind)
	assert.Equal(t, 1, logs.count("queue receive failing"), "one warning for the queue's outage, not one per worker")
}

func TestWorkerFailedSettlementShowsOnTheSpan(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	spans := tracetest.NewSpanRecorder()

	start(
		t,
		receiving(f, queue.Config{}, traced(spans, newMeter(t)), handle("orders", func(context.Context, order) error {
			return nil
		})),
	)

	d := newDelivery(jsonMessage(t, "m1", order{}), 1)
	d.settleErr = errBroken

	f.push("orders", d)

	assert.Equal(t, "ack", d.wait(t).kind)

	var span sdktrace.ReadOnlySpan

	require.Eventually(t, func() bool {
		for _, s := range spans.Ended() {
			if s.Name() == "process orders" {
				span = s

				return true
			}
		}

		return false
	}, 5*time.Second, time.Millisecond)

	assert.Contains(t, span.Attributes(), attribute.String("queue.settlement", "none"))
	assert.Equal(t, codes.Error, span.Status().Code)
	assert.Contains(t, span.Status().Description, "settling: broken backend")
}
