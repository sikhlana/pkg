package queue_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/codec"
	"go.saifmahmud.name/pkg/queue"
)

// noop is a handler that does nothing.
func noop(context.Context, order) error { return nil }

// onTwo returns the options of an app whose broker main is on m and partner on p.
func onTwo(m, p *fakeBackend, opts ...fx.Option) fx.Option {
	return fx.Options(append([]fx.Option{
		queue.Module,
		queue.ProvideBroker("main"), queue.ProvideBroker("partner"),
		queue.ProvideBackend("first", m.factory), queue.ProvideBackend("second", p.factory),
		provideConfig(queue.Config[noBackends]{"main": {Backend: "first"}, "partner": {Backend: "second"}}),
	}, opts...)...)
}

// onEach returns the options of an app with a broker on each of backends, under its name there.
func onEach(each map[string]*fakeBackend, opts ...fx.Option) fx.Option {
	all := []fx.Option{
		queue.Module,
		queue.ProvideBackend(fakeName, func() func(string, struct{}) queue.Backend {
			return func(broker string, _ struct{}) queue.Backend { return each[broker] }
		}),
	}

	for broker := range each {
		all = append(all, queue.ProvideBroker(broker))
	}

	return fx.Options(append(all, opts...)...)
}

// flushedApp is an app with a hook that stops after everything else it hooks, as a telemetry flush does.
type flushedApp struct {
	*fx.App

	// began is when the app last began to stop, or to start when its start failed, and flushed how long after it the hook
	// ran, or negative when it was skipped.
	began   time.Time
	flushed time.Duration
}

// newFlushed builds a flushedApp of opts.
func newFlushed(t *testing.T, opts ...fx.Option) *flushedApp {
	t.Helper()

	a := &flushedApp{}
	a.App = fx.New(
		fx.NopLogger,
		fx.Invoke(func(lc fx.Lifecycle) {
			lc.Append(fx.StopHook(func() { a.flushed = time.Since(a.began) }))
		}),
		fx.Options(opts...),
	)
	require.NoError(t, a.Err())

	return a
}

// within15s runs step, the app's Start or Stop, on a context that ends after fx's default timeout of 15s.
func (a *flushedApp) within15s(t *testing.T, step func(context.Context) error) error {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	a.began, a.flushed = time.Now(), -1

	return step(ctx)
}

// waitServing waits for w to serve.
func waitServing(t *testing.T, w *queue.Worker) {
	t.Helper()

	check := w.Check()

	require.Eventually(t, func() bool { return check(t.Context()) == nil }, 5*time.Second, time.Millisecond)
}

func TestBrokerNobodyDeclares(t *testing.T) {
	t.Parallel()

	direct := inGroup(func() queue.Handler { return queue.NewHandler("mian", "orders", noop) })

	for name, tc := range map[string]struct {
		opt     fx.Option
		message string
	}{
		"in the config": {
			provideConfig(queue.Config[noBackends]{"mian": {}}), "queue.mian names no declared broker",
		},
		"by a handler":                    {handleOn("partner", "orders", noop), `no broker "partner" is declared`},
		"by a handler put in the group":   {direct, `no broker "mian" is declared`},
		"by a queue declared for sending": {queue.DeclareQueue("partner", "invoices"), `no broker "partner" is declared`},
		"by a runner":                     {queue.ProvideRunner("partner"), `no broker "partner" is declared`},
		"by the group, beside main's runner": {
			fx.Options(direct, queue.ProvideRunner("main")), `no broker "mian" is declared`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFakeBackend()

			// Collecting the runners asks for each one's worker, as kernelrun does.
			err := unusedErr(
				queue.Module,
				queue.ProvideBroker("main"),
				queue.ProvideBackend(fakeName, f.factory),
				tc.opt,
				fx.Invoke(func(runnersParams) {}),
			)

			require.ErrorIs(t, err, queue.ErrUndeclared)
			require.ErrorContains(t, err, tc.message)
			require.ErrorContains(t, err, "declared: main")
			assert.Empty(t, f.recorded(), "nothing opens")
		})
	}
}

func TestBrokerWithAnInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "Main", "main.eu", "main:eu", `main"`} {
		for where, opt := range map[string]fx.Option{
			"declared":                  queue.ProvideBroker(name),
			"named by a handler":        handleOn(name, "orders", noop),
			"named by a declared queue": queue.DeclareQueue(name, "orders"),
			"named by a runner":         queue.ProvideRunner(name),
		} {
			require.ErrorIs(
				t,
				unusedErr(queue.Module, queue.ProvideMemory(), opt),
				queue.ErrInvalidName,
				"%q %s",
				name,
				where,
			)
		}
	}
}

func TestBrokerDeclaredTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	err := unusedErr(queue.Module, queue.ProvideMemory(), queue.ProvideBroker("main"), queue.ProvideBroker("main"))

	assert.ErrorContains(t, err, `*queue.Worker[name="queue:worker:main"]`)
}

func TestNoBroker(t *testing.T) {
	t.Parallel()

	a := launch(t, queue.Module)

	_, err := a.Brokers.Sender("main")

	require.ErrorIs(t, err, queue.ErrUndeclared)
	assert.ErrorContains(t, err, `no broker "main" is declared; none declared`)
}

func TestSenderByName(t *testing.T) {
	t.Parallel()

	a := build(t, on(newFakeBackend(), entry{}))

	again, err := a.Brokers.Sender("main")
	require.NoError(t, err)
	assert.Same(t, a.Sender, again)

	_, err = a.Brokers.Sender("Main")
	require.ErrorIs(t, err, queue.ErrInvalidName)

	_, err = a.Brokers.Sender("partner")
	require.ErrorIs(t, err, queue.ErrUndeclared)
	assert.ErrorContains(t, err, "declared: main")
}

func TestTwoBrokersEachGetTheirOwnMessages(t *testing.T) {
	t.Parallel()

	var partner queue.Sender

	m, p := newFakeBackend(), newFakeBackend()
	a := build(t, onTwo(m, p,
		queue.DeclareQueue("main", "orders"), queue.DeclareQueue("partner", "orders"),
		queue.DeclareQueue("partner", "invoices"), sending("partner", &partner)))

	require.NoError(t, a.Sender.Send(t.Context(), "orders", order{ID: 1}, queue.WithID("a")))
	require.NoError(t, partner.Send(t.Context(), "orders", order{ID: 2}, queue.WithID("b")))

	require.Len(t, m.sends(), 1)
	assert.Equal(t, "a", m.sends()[0].msg.ID)
	require.Len(t, p.sends(), 1)
	assert.Equal(t, "b", p.sends()[0].msg.ID)

	err := a.Sender.Send(t.Context(), "invoices", order{})

	require.ErrorIs(t, err, queue.ErrUndeclared, "it's declared on partner alone")
	assert.ErrorContains(t, err, `queue "invoices" on broker "main", declared: orders`)
}

func TestBrokerTheCommandDoesNotUseIsNotOpened(t *testing.T) {
	t.Parallel()

	m, p := newFakeBackend(), newFakeBackend()
	p.openSenderErr = errBroken

	a := build(t, onTwo(m, p, queue.DeclareQueue("main", "orders"), handleOn("partner", "orders", noop)))

	require.NoError(t, a.Sender.Send(t.Context(), "orders", order{ID: 1}))
	assert.Zero(t, p.built.Load())
}

func TestCommandBuildsCodecsAndTelemetryOnlyForABrokerItUses(t *testing.T) {
	t.Parallel()

	asking := fx.Invoke(func(b *queue.Brokers) error {
		_, err := b.Sender("main")

		return err
	})

	// inputs are what sending and receiving take, each one this command can't build.
	inputs := map[string]fx.Option{
		"codec":           queue.ProvideCodec(func() (codec.Codec, error) { return nil, errBroken }),
		"logger":          fx.Provide(func() (*slog.Logger, error) { return nil, errBroken }),
		"tracer provider": fx.Provide(func() (trace.TracerProvider, error) { return nil, errBroken }),
		"meter provider":  fx.Provide(func() (metric.MeterProvider, error) { return nil, errBroken }),
		"propagator":      fx.Provide(func() (propagation.TextMapPropagator, error) { return nil, errBroken }),
	}
	inputs["every one of them"] = fx.Options(slices.Collect(maps.Values(inputs))...)

	for name, tt := range map[string]struct {
		opts fx.Option
		want error
	}{
		"a broker nothing uses":        {opts: fx.Options()},
		"a handler without its runner": {opts: handle("orders", noop)},
		"a handler in the group":       {opts: inGroup(func() queue.Handler { return queue.NewHandler("main", "orders", noop) })},
		"a queue declared for sending": {opts: queue.DeclareQueue("main", "orders")},
		"a spy for the brokers": {opts: fx.Options(asking, fx.Decorate(func() *queue.Brokers {
			return queue.NewBrokers(map[string]queue.Sender{"main": &spySender{}})
		}))},

		"the brokers": {opts: fx.Invoke(func(*queue.Brokers) {}), want: errBroken},
		"a sender":    {opts: asking, want: errBroken},
		"a worker": {
			opts: fx.Invoke(fx.Annotate(func(*queue.Worker) {}, fx.ParamTags(queue.WorkerNameTag("main")))),
			want: errBroken,
		},
		"a runner": {opts: fx.Options(queue.ProvideRunner("main"), fx.Invoke(func(runnersParams) {})), want: errBroken},
		"a handler in the group that takes the brokers": {
			opts: inGroup(func(*queue.Brokers) queue.Handler { return queue.NewHandler("main", "orders", noop) }),
			want: errBroken,
		},
	} {
		for input, broken := range inputs {
			t.Run(name+", "+input, func(t *testing.T) {
				t.Parallel()

				require.ErrorIs(t, unusedErr(on(newFakeBackend(), entry{}, tt.opts, broken)), tt.want)
			})
		}
	}
}

func TestBrokerInUseThatCannotBeReachedFailsStartup(t *testing.T) {
	t.Parallel()

	var partner queue.Sender

	p := newFakeBackend()
	p.openSenderErr = errBroken
	err := buildErr(t, onTwo(newFakeBackend(), p, sending("partner", &partner)))

	require.ErrorIs(t, err, errBroken)
	require.ErrorContains(t, err, `opening sender for broker "partner"`)

	p = newFakeBackend()
	p.openRecvs["orders"] = errBroken
	err = buildErr(t, onTwo(newFakeBackend(), p, queue.ProvideRunner("partner"), handleOn("partner", "orders", noop)))

	require.ErrorIs(t, err, errBroken)
	assert.ErrorContains(t, err, `opening receiver for queue "orders" on broker "partner"`)
}

func TestBrokerOpensBeforeItsUserStartsAndClosesAfterItStops(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	a := launch(t, on(f, entry{}, fx.Invoke(func(lc fx.Lifecycle, brokers *queue.Brokers) error {
		_, err := brokers.Sender("main")

		lc.Append(fx.StartStopHook(func() { f.record("start-user") }, func() { f.record("stop-user") }))

		return err
	})))

	a.stop()

	assert.Equal(t, []string{"open-sender", "start-user", "stop-user", "close-sender"}, f.recorded())
}

func TestBrokersThatAreDownCloseTogether(t *testing.T) {
	t.Parallel()

	for _, brokers := range [][]string{{"main"}, {"main", "bulk"}, {"main", "bulk", "partner"}} {
		t.Run(strings.Join(brokers, ","), func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				each := map[string]*fakeBackend{}
				opts := []fx.Option{fx.Invoke(func(runnersParams) {})}

				for _, broker := range brokers {
					each[broker] = newFakeBackend()
					each[broker].closeHangs, each[broker].sendCloseHangs = true, true

					opts = append(opts, queue.ProvideRunner(broker), handleOn(broker, "orders", noop))
				}

				a := newFlushed(t, onEach(each, opts...))

				for _, round := range []string{"the first run", "after a restart"} {
					require.NoError(t, a.Start(t.Context()), round)

					err := a.within15s(t, a.Stop)

					for _, broker := range brokers {
						require.ErrorContains(t, err,
							fmt.Sprintf("closing sender for broker %q: %v", broker, context.DeadlineExceeded), round)
					}

					assert.Equal(
						t,
						10*time.Second,
						a.flushed,
						"%s: 5s for the receiving halves, then 5s for the send halves",
						round,
					)
				}
			})
		})
	}
}

func TestSendHalvesCloseTogetherWhenAStartFails(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var s queue.Sender

		each := map[string]*fakeBackend{"main": newFakeBackend(), "bulk": newFakeBackend(), "partner": newFakeBackend()}
		each["main"].sendCloseHangs, each["bulk"].sendCloseHangs = true, true
		each["partner"].openSenderErr = errBroken

		a := newFlushed(t, onEach(each, sending("main", &s), sending("bulk", &s), sending("partner", &s)))

		require.ErrorIs(t, a.within15s(t, a.Start), errBroken)
		assert.Equal(t, 5*time.Second, a.flushed, "the rollback waits for both that opened, together")
		assert.Equal(t, []string{"open-sender", "close-sender"}, each["main"].recorded())
		assert.Equal(t, []string{"open-sender", "close-sender"}, each["bulk"].recorded())
		assert.Equal(t, []string{"open-sender"}, each["partner"].recorded())
	})
}

func TestSendBlockedOnOneBrokerTakesNoTimeFromAnother(t *testing.T) {
	t.Parallel()

	for _, order := range [][]string{{"main", "partner"}, {"partner", "main"}} {
		t.Run(order[1]+" stopped first", func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				var (
					a       *flushedApp
					partner queue.Sender
					lastErr error
					last    time.Duration
				)

				m, p := newFakeBackend(), newFakeBackend()
				m.sendGate, m.sending = make(chan struct{}), make(chan struct{})
				p.sendGate, p.sending = make(chan struct{}), make(chan struct{})

				users := map[string]fx.Option{
					"partner": sending("partner", &partner),
					// main's user sends a last message as it stops, which the broker takes 3s over.
					"main": fx.Invoke(func(lc fx.Lifecycle, brokers *queue.Brokers) error {
						s, err := brokers.Sender("main")

						lc.Append(fx.StopHook(func(ctx context.Context) {
							time.AfterFunc(3*time.Second, func() { close(m.sendGate) })

							lastErr = s.Send(ctx, "orders", struct{}{})
							last = time.Since(a.began)
						}))

						return err
					}),
				}

				a = newFlushed(
					t,
					onTwo(m, p, queue.DeclareQueue("main", "orders"), queue.DeclareQueue("partner", "orders"),
						users[order[0]], users[order[1]]),
				)
				require.NoError(t, a.Start(t.Context()))

				blocked := make(chan error, 1)

				go func() { blocked <- partner.Send(context.WithoutCancel(t.Context()), "orders", struct{}{}) }()

				<-p.sending

				require.NoError(t, a.within15s(t, a.Stop))
				require.NoError(t, lastErr)
				assert.Equal(t, 3*time.Second, last, "main's last message has the stop to itself")
				require.ErrorIs(t, <-blocked, context.Canceled)
				assert.Equal(t, 14*time.Second, a.flushed, "the blocked send leaves later stop hooks the last second")
				assert.Equal(t, []string{"open-sender", "close-sender"}, m.recorded())
				assert.Equal(t, []string{"open-sender", "close-sender"}, p.recorded())
			})
		})
	}
}

func TestBrokerTakesSendsUntilItsOwnUsersHaveStopped(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var (
			a                 *flushedApp
			onMain, onPartner error
			sent              time.Duration
		)

		m, p := newFakeBackend(), newFakeBackend()
		p.sendCloseHangs = true

		a = newFlushed(t, onTwo(m, p, queue.DeclareQueue("main", "orders"), queue.DeclareQueue("partner", "orders"),
			fx.Invoke(func(lc fx.Lifecycle, brokers *queue.Brokers) error {
				main, err := brokers.Sender("main")
				if err != nil {
					return err
				}

				var partner queue.Sender

				// partner is asked for after this hook, so fx stops partner first and then runs it.
				lc.Append(fx.StopHook(func(ctx context.Context) {
					onMain = main.Send(ctx, "orders", struct{}{})
					onPartner = partner.Send(ctx, "orders", struct{}{})
					sent = time.Since(a.began)
				}))

				partner, err = brokers.Sender("partner")

				return err
			})))
		require.NoError(t, a.Start(t.Context()))
		require.ErrorIs(t, a.within15s(t, a.Stop), context.DeadlineExceeded)

		require.NoError(t, onMain)
		require.ErrorIs(
			t,
			onPartner,
			queue.ErrNotStarted,
			"partner refuses sends from its own stop on, while it closes",
		)
		assert.Zero(t, sent, "nothing waits for partner to close")
		assert.Equal(t, 5*time.Second, a.flushed)
	})
}

func TestWhatASendHalfIsBuiltFromOutlastsIt(t *testing.T) {
	t.Parallel()

	// hook appends a hook that says when it stopped.
	type hook func(lc fx.Lifecycle)

	for name, provide := range map[string]func(f *fakeBackend, stopping hook) fx.Option{
		"a client its backend's constructor hooks": func(f *fakeBackend, stopping hook) fx.Option {
			return queue.ProvideBackend(fakeName, func(lc fx.Lifecycle) func(string, struct{}) queue.Backend {
				stopping(lc)

				return func(string, struct{}) queue.Backend { return f }
			})
		},
		"a telemetry provider's flush": func(f *fakeBackend, stopping hook) fx.Option {
			return fx.Options(queue.ProvideBackend(fakeName, f.factory), fx.Provide(func(lc fx.Lifecycle) trace.TracerProvider {
				stopping(lc)

				return tracenoop.NewTracerProvider()
			}))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				var (
					a       *flushedApp
					stopped time.Duration
				)

				f := newFakeBackend()
				f.sendCloseHangs = true

				a = newFlushed(t, queue.Module, queue.ProvideBroker("main"), sending("main", new(queue.Sender)),
					provide(f, func(lc fx.Lifecycle) {
						lc.Append(fx.StopHook(func() { stopped = time.Since(a.began) }))
					}))
				require.NoError(t, a.Start(t.Context()))
				require.ErrorIs(t, a.within15s(t, a.Stop), context.DeadlineExceeded)
				assert.Equal(t, 5*time.Second, stopped, "it stops once the send half has closed")
			})
		})
	}
}

func TestSenderAskedForAfterStart(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	a := launch(t, on(f, entry{}, queue.DeclareQueue("main", "orders")))

	_, err := a.Brokers.Sender("main")

	require.ErrorIs(t, err, queue.ErrStarted)
	require.ErrorContains(t, err, `"main"`)

	a.stop()

	_, err = a.Brokers.Sender("main")
	require.NoError(t, err, "once the app has stopped, the broker opens with its next start")
	assert.Empty(t, f.recorded())
}

func TestSenderAskedForAfterStartOfABrokerItsWorkerOpened(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	a := launch(t, on(f, entry{}, queue.ProvideRunner("main"), handle("orders", noop)))

	s, err := a.Brokers.Sender("main")
	require.NoError(t, err)
	require.NoError(t, s.Send(t.Context(), "orders", order{ID: 1}))
	assert.Len(t, f.sends(), 1)
}

func TestWorkerHeldWithoutItsRunnerOpensNothing(t *testing.T) {
	t.Parallel()

	var w *queue.Worker

	f := newFakeBackend()

	launch(t, on(f, entry{}, handle("orders", noop), holding("main", &w)))

	require.ErrorIs(t, w.Check()(t.Context()), queue.ErrNotServing)
	assert.Empty(t, f.recorded(), "a command that reads a worker's check without running it connects to nothing")
}

func TestHandlerMaySendToItsOwnBrokerAndAnother(t *testing.T) {
	t.Parallel()

	// relay sends what it gets on to a queue on each broker.
	relay := func(brokers *queue.Brokers) (func(context.Context, order) error, error) {
		own, err := brokers.Sender("main")
		if err != nil {
			return nil, err
		}

		other, err := brokers.Sender("partner")
		if err != nil {
			return nil, err
		}

		return func(ctx context.Context, o order) error {
			return errors.Join(own.Send(ctx, "receipts", o), other.Send(ctx, "invoices", o))
		}, nil
	}

	for name, handler := range map[string]fx.Option{
		"through ProvideHandler": queue.ProvideHandler[order]("main", "orders", relay),
		"in the handler group": inGroup(func(brokers *queue.Brokers) (queue.Handler, error) {
			handle, err := relay(brokers)

			return queue.NewHandler("main", "orders", handle), err
		}),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			m, p := newFakeBackend(), newFakeBackend()
			a := start(t, onTwo(m, p, queue.ProvideRunner("main"), handler,
				queue.DeclareQueue("main", "receipts"), queue.DeclareQueue("partner", "invoices")))
			d := newDelivery(jsonMessage(t, "m1", order{ID: 7}), 1)

			m.push("orders", d)

			assert.Equal(t, settled{kind: "ack"}, d.wait(t))
			require.Len(t, m.sends(), 1)
			assert.Equal(t, "receipts", m.sends()[0].name)
			require.Len(t, p.sends(), 1)
			assert.Equal(t, "invoices", p.sends()[0].name)

			require.NoError(
				t,
				a.Sender.Send(t.Context(), "orders", order{ID: 8}),
				"a handled queue is one the app sends to",
			)
		})
	}
}

func TestBrokersMayEachHandleAQueueOfOneName(t *testing.T) {
	t.Parallel()

	type received struct {
		broker string
		id     int
	}

	// record returns a handler that says which broker it was registered on.
	record := func(broker string, got chan<- received) func(context.Context, order) error {
		return func(_ context.Context, o order) error {
			got <- received{broker: broker, id: o.ID}

			return nil
		}
	}

	for name, register := range map[string]func(broker string, got chan<- received) fx.Option{
		"through ProvideHandler": func(broker string, got chan<- received) fx.Option {
			return handleOn(broker, "orders", record(broker, got))
		},
		"in the handler group": func(broker string, got chan<- received) fx.Option {
			return inGroup(func() queue.Handler { return queue.NewHandler(broker, "orders", record(broker, got)) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var partner *queue.Worker

			got := make(chan received, 2)
			m, p := newFakeBackend(), newFakeBackend()
			a := start(t, onTwo(m, p, register("main", got), register("partner", got),
				queue.ProvideRunner("main"), queue.ProvideRunner("partner"), holding("partner", &partner)))

			waitServing(t, partner)
			assert.Len(t, a.runners, 2)
			m.push("orders", newDelivery(jsonMessage(t, "m1", order{ID: 1}), 1))
			p.push("orders", newDelivery(jsonMessage(t, "m2", order{ID: 2}), 1))

			assert.ElementsMatch(t, []received{{"main", 1}, {"partner", 2}}, []received{<-got, <-got})
		})
	}
}

func TestRunnerOpensItsOwnBrokerAlone(t *testing.T) {
	t.Parallel()

	got := make(chan int, 1)
	m, p := newFakeBackend(), newFakeBackend()
	a := launch(t, onTwo(m, p, handleOn("main", "orders", noop), queue.ProvideRunner("partner"),
		handleOn("partner", "orders", func(_ context.Context, o order) error {
			got <- o.ID

			return nil
		})))

	a.run()
	p.push("orders", newDelivery(jsonMessage(t, "m1", order{ID: 3}), 1))

	assert.Equal(t, 3, <-got)
	assert.Zero(t, m.built.Load())
}

func TestEachWorkerServesStopsAndDrainsOnItsOwn(t *testing.T) {
	t.Parallel()

	var main, partner *queue.Worker

	held, release := make(chan struct{}), make(chan struct{})
	m, p := newFakeBackend(), newFakeBackend()
	a := launch(t, onTwo(m, p, queue.ProvideRunner("main"), queue.ProvideRunner("partner"),
		handleOn("main", "orders", func(context.Context, order) error {
			close(held)
			<-release

			return nil
		}),
		handleOn("partner", "orders", noop), holding("main", &main), holding("partner", &partner)))

	require.Len(t, a.runners, 2)

	var wg sync.WaitGroup

	stops := map[string]context.CancelFunc{}

	for _, rn := range a.runners {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		stops[rn.Name] = cancel

		if rn.Name == "queue:main" {
			require.ErrorIs(t, main.Check()(t.Context()), queue.ErrNotServing)
		}

		wg.Go(func() { assert.NoError(t, rn.Func(ctx)) })
	}

	waitServing(t, main)
	waitServing(t, partner)

	inFlight := newDelivery(jsonMessage(t, "m1", order{}), 1)
	m.push("orders", inFlight)
	<-held

	stops["queue:main"]()
	require.Eventually(t, func() bool { return main.Check()(t.Context()) != nil }, 5*time.Second, time.Millisecond)
	require.NoError(t, partner.Check()(t.Context()), "partner's worker serves on")

	d := newDelivery(jsonMessage(t, "m2", order{}), 1)
	p.push("orders", d)
	assert.Equal(t, "ack", d.wait(t).kind, "and handles messages while main's drains")

	close(release)
	assert.Equal(t, "ack", inFlight.wait(t).kind, "main's attempt in flight runs to its end")

	stops["queue:partner"]()
	wg.Wait()
}

// spySender records what it's given.
type spySender struct {
	mu   sync.Mutex
	sent []string
}

// Send records name.
func (s *spySender) Send(_ context.Context, name string, _ any, _ ...queue.SendOption) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.sent = append(s.sent, name)

	return nil
}

// viaSender is a fake backend that settles deliveries through its send half, as amqpqueue retries them.
type viaSender struct {
	*fakeBackend

	sender atomic.Pointer[queue.SendCloser]
}

// OpenSender opens the send half, and keeps it.
func (b *viaSender) OpenSender(ctx context.Context) (queue.SendCloser, error) {
	s, err := b.fakeBackend.OpenSender(ctx)
	if err == nil {
		b.sender.Store(&s)
	}

	return s, err
}

// viaSenderDelivery is a delivery from a viaSender.
type viaSenderDelivery struct {
	*fakeDelivery

	b *viaSender
}

// Retry sends the message again through the backend's own send half, failing when nothing opened it.
func (d viaSenderDelivery) Retry(ctx context.Context, after time.Duration) error {
	s := d.b.sender.Load()

	if s == nil {
		return fmt.Errorf("retrying: %w", errBroken)
	}

	if err := (*s).Send(ctx, "orders", d.msg); err != nil {
		return err
	}

	return d.fakeDelivery.Retry(ctx, after)
}

func TestWorkerSettlesThroughTheRealSendHalfBesideASpy(t *testing.T) {
	t.Parallel()

	spy := &spySender{}
	b := &viaSender{fakeBackend: newFakeBackend()}
	a := start(
		t,
		queue.Module,
		queue.ProvideBroker("main"),
		queue.ProvideRunner("main"),
		queue.ProvideBackend(fakeName, factoryOf(b)),
		fx.Decorate(func() *queue.Brokers { return queue.NewBrokers(map[string]queue.Sender{"main": spy}) }),
		queue.ProvideHandler[order](
			"main",
			"orders",
			func(brokers *queue.Brokers) (func(context.Context, order) error, error) {
				s, err := brokers.Sender("main")

				return func(ctx context.Context, o order) error {
					return errors.Join(s.Send(ctx, "receipts", o), errBroken)
				}, err
			},
		),
	)

	assert.Same(t, spy, a.Sender)

	d := viaSenderDelivery{fakeDelivery: newDelivery(jsonMessage(t, "m1", order{}), 1), b: b}
	b.push("orders", d)

	assert.Equal(t, "retry", d.wait(t).kind)
	assert.Equal(t, []string{"receipts"}, spy.sent, "the handler sends through the spy")
	require.Len(t, b.sends(), 1)
	assert.Equal(t, "orders", b.sends()[0].name, "the worker through the backend")
}

func TestSpyLeavesNoProducerToBuild(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	a := launch(t, on(f, entry{}, fx.Decorate(func() *queue.Brokers {
		return queue.NewBrokers(map[string]queue.Sender{"main": &spySender{}})
	})))

	_, err := a.Brokers.Sender("main")

	require.NoError(t, err, "a spy is there whenever it's asked for")
	assert.Zero(t, f.built.Load())
}

func TestNewBrokers(t *testing.T) {
	t.Parallel()

	spy := &spySender{}
	senders := map[string]queue.Sender{"main": spy}
	brokers := queue.NewBrokers(senders)

	delete(senders, "main")

	s, err := brokers.Sender("main")
	require.NoError(t, err)
	assert.Same(t, spy, s)

	_, err = brokers.Sender("partner")
	require.ErrorIs(t, err, queue.ErrUndeclared)
	require.ErrorContains(t, err, `no broker "partner" is declared; declared: main`)

	_, err = brokers.Sender("Partner")
	assert.ErrorIs(t, err, queue.ErrInvalidName)
}

func TestTelemetryTellsBrokersApart(t *testing.T) {
	t.Parallel()

	var partner queue.Sender

	meters, spans, logs := newMeter(t), tracetest.NewSpanRecorder(), &recorder{}

	// Each order's ID says how its attempt ends.
	settle := func(_ context.Context, o order) error {
		return map[int]error{2: errBroken, 3: queue.ErrDeadLetter, 4: queue.ErrDrop}[o.ID]
	}

	m, p := newFakeBackend(), newFakeBackend()
	a := build(t, onTwo(m, p, traced(spans, meters), logs.option(), sending("partner", &partner),
		queue.ProvideRunner("main"), queue.ProvideRunner("partner"),
		handleOn("main", "orders", settle), handleOn("partner", "orders", settle)))

	a.run()

	// partner gets twice what main does.
	for times, to := range []struct {
		sender  queue.Sender
		backend *fakeBackend
	}{{a.Sender, m}, {partner, p}} {
		for range times + 1 {
			require.NoError(t, to.sender.Send(t.Context(), "orders", order{}))

			for id := range 5 {
				d := newDelivery(jsonMessage(t, "m", order{ID: id + 1}), 1)

				if id+1 == 5 {
					d.settleErr = queue.ErrLeaseLost
				}

				to.backend.push("orders", d)
				d.wait(t)
			}
		}
	}

	onBroker := func(name string) attribute.KeyValue { return attribute.String("queue.broker", name) }

	require.Eventually(t, func() bool { return meters.processed(t) == 15 }, 5*time.Second, time.Millisecond)

	for name, each := range map[string]int64{"main": 1, "partner": 2} {
		assert.Equal(t, 5*each, int64(meters.processed(t, onBroker(name))), name)

		for metric, want := range map[string]int64{
			"messaging.client.sent.messages":     each,
			"messaging.client.consumed.messages": 5 * each,
			"queue.retried.messages":             each,
			"queue.dead_lettered.messages":       each,
			"queue.dropped.messages":             each,
			"queue.lease.lost":                   each,
		} {
			assert.Equal(t, want, meters.sum(t, metric, onBroker(name)), "%s on %s", metric, name)
		}

		for message, want := range map[string]int64{
			"queue message retried":       each,
			"queue message dead-lettered": each,
			"queue message dropped":       each,
			"settling queue message":      each,
		} {
			assert.Equal(t, want, int64(logs.countOn(name, message)), "%q on %s", message, name)
		}
	}

	onSpans := map[attribute.Value]int{}

	for _, s := range spans.Ended() {
		set := attribute.NewSet(s.Attributes()...)
		v, _ := set.Value("queue.broker")
		onSpans[v]++
	}

	assert.Equal(t, map[attribute.Value]int{
		attribute.StringValue("main"): 6, attribute.StringValue("partner"): 12,
	}, onSpans, "every send's span and every attempt's")
}
