package queue_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/queue"
)

// Interface checks for what the package exports.
var (
	_ queue.Backend = (*queue.Memory)(nil)
	_ queue.Sender  = (*queue.Producer)(nil)
)

func TestBackendNotRegistered(t *testing.T) {
	t.Parallel()

	err := unusedErr(on(newFakeBackend(), entry{Backend: "kafka"}, queue.ProvideMemory()))

	require.ErrorIs(t, err, queue.ErrUndeclared)
	assert.ErrorContains(t, err, `queue.main.backend "kafka" names no declared backend; declared: fake, memory`)
}

func TestBackendUnsetWithOneRegistered(t *testing.T) {
	t.Parallel()

	for name, opts := range map[string][]fx.Option{
		"a broker with no entry": nil,
		"an entry with no backend": {
			provideConfig(queue.Config[noBackends]{"main": {Concurrency: 1}}),
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got := make(chan order, 1)
			a := start(t, append(opts,
				queue.Module,
				queue.ProvideBroker("main"),
				queue.ProvideMemory(),
				queue.ProvideRunner("main"),
				handle("orders", func(_ context.Context, o order) error {
					got <- o

					return nil
				}),
			)...)

			require.NoError(t, a.Sender.Send(t.Context(), "orders", order{ID: 1}))
			assert.Equal(t, order{ID: 1}, <-got, "messages go through the memory backend")
		})
	}
}

func TestBackendUnsetWithSeveralRegistered(t *testing.T) {
	t.Parallel()

	err := unusedErr(on(newFakeBackend(), entry{}, queue.ProvideMemory()))

	require.ErrorIs(t, err, queue.ErrChoiceRequired)
	require.ErrorContains(t, err, "queue.main.backend is unset")
	assert.ErrorContains(t, err, "declared: fake, memory")
}

func TestBackendNone(t *testing.T) {
	t.Parallel()

	for _, backend := range []string{"", "memory"} {
		t.Run("backend "+backend, func(t *testing.T) {
			t.Parallel()

			err := unusedErr(queue.Module, queue.ProvideBroker("main"),
				provideConfig(queue.Config[noBackends]{"main": {Backend: backend}}))

			require.ErrorIs(t, err, queue.ErrNothingDeclared)
			assert.ErrorContains(t, err, "queue")
		})
	}
}

func TestEveryBrokersBackendIsResolvedAndTheFailuresJoined(t *testing.T) {
	t.Parallel()

	err := unusedErr(
		queue.Module, queue.ProvideMemory(),
		queue.ProvideBroker("main"), queue.ProvideBroker("partner"), queue.ProvideBroker("scratch"),
		provideConfig(queue.Config[noBackends]{"main": {Backend: "kafka"}, "partner": {Backend: "nats"}}),
	)

	require.ErrorIs(t, err, queue.ErrUndeclared)
	require.ErrorContains(t, err, `queue.main.backend "kafka"`)
	assert.ErrorContains(t, err, `queue.partner.backend "nats"`)
}

func TestBackendDuplicateName(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	err := unusedErr(on(f, entry{}, queue.ProvideBackend(fakeName, f.factory)))

	require.ErrorIs(t, err, queue.ErrDuplicateBackend)
	assert.ErrorContains(t, err, `"fake"`)
}

func TestBackendInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "Memory", "a.b", "a:b", "a b", "ä"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := unusedErr(queue.Module, queue.ProvideBackend(name, newFakeBackend().factory))

			require.ErrorIs(t, err, queue.ErrInvalidName)
		})
	}
}

func TestBackendConstructorOfAnotherShape(t *testing.T) {
	t.Parallel()

	err := unusedErr(queue.Module, queue.ProvideBackend(fakeName, func() queue.Backend { return newFakeBackend() }))

	require.ErrorIs(t, err, queue.ErrInvalidBuild)
	assert.ErrorContains(t, err, `backend "fake"`)
}

func TestBackendABrokerIsNotOnIsNeverBuilt(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	a := start(t, receiving(f, entry{Backend: "memory"}, queue.ProvideMemory(),
		handle("orders", func(_ context.Context, _ order) error { return nil })))

	require.NoError(t, a.Sender.Send(t.Context(), "orders", order{ID: 1}))
	a.stop()

	assert.Zero(t, f.built.Load())
	assert.Empty(t, f.recorded())
}

func TestBackendIsBuiltOnceForSendingAndReceiving(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()

	start(t, receiving(f, entry{}, handle("orders", func(context.Context, order) error { return nil })))

	assert.Equal(t, int32(1), f.built.Load())
}

func TestBackendNothingUsesIsNeverBuilt(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	app := fx.New(fx.NopLogger, on(f, entry{}, queue.DeclareQueue("main", "orders")))

	require.NoError(t, app.Err())
	require.NoError(t, app.Start(t.Context()))
	require.NoError(t, app.Stop(t.Context()))
	assert.Zero(t, f.built.Load())
}

func TestSectionIsCheckedOnceTheBrokerIsUsed(t *testing.T) {
	t.Parallel()

	opts := fx.Options(
		queue.Module, queue.ProvideBroker("main"), provideAMQP(newFakeBackend()),
		provideConfig(queue.Config[appBackends]{"main": {Backend: "amqp"}}),
	)

	require.NoError(t, unusedErr(opts), "a command that neither sends nor receives starts on an incomplete section")

	var (
		sender queue.Sender
		worker *queue.Worker
	)

	for name, use := range map[string]fx.Option{
		"its sender": sending("main", &sender),
		"its worker": holding("main", &worker),
		"its runner": fx.Options(queue.ProvideRunner("main"), fx.Invoke(func(runnersParams) {})),
	} {
		assert.ErrorContains(t, unusedErr(opts, use), "queue.main.amqp.addr: fails required", name)
	}
}

func TestStagedSectionIsNotChecked(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()

	require.NoError(t, buildErr(t,
		queue.Module, queue.ProvideBroker("main"), queue.ProvideMemory(), provideAMQP(f),
		provideConfig(queue.Config[appBackends]{"main": {Backend: "memory"}}),
	))
	assert.Zero(t, f.built.Load())
}

func TestSectionForABackendTheAppDoesNotListFailsStartup(t *testing.T) {
	t.Parallel()

	err := unusedErr(queue.Module, queue.ProvideMemory(), provideConfig(queue.Config[appBackends]{}))

	require.ErrorIs(t, err, queue.ErrUndeclared)
	require.ErrorContains(t, err, "field AMQP")
	assert.ErrorContains(t, err, "registered: memory")
}

func TestSectionOfAnotherTypeFailsStartup(t *testing.T) {
	t.Parallel()

	type backends struct {
		AMQP noBackends `mapstructure:"amqp" validate:"-"`
	}

	err := unusedErr(queue.Module, provideAMQP(newFakeBackend()), provideConfig(queue.Config[backends]{}))

	require.ErrorIs(t, err, queue.ErrInvalidBuild)
	require.ErrorContains(t, err, "queue_test.noBackends")
	assert.ErrorContains(t, err, "queue_test.amqpSection")
}

func TestBackendGetsItsBrokersNameAndSection(t *testing.T) {
	t.Parallel()

	given := map[string]amqpSection{}

	require.NoError(t, unusedErr(
		queue.Module, queue.ProvideBroker("main"), queue.ProvideBroker("partner"),
		queue.ProvideBackend("amqp", func() func(string, amqpSection) queue.Backend {
			return func(name string, c amqpSection) queue.Backend {
				given[name] = c

				return newFakeBackend()
			}
		}),
		provideConfig(queue.Config[appBackends]{"main": {Backends: appBackends{AMQP: amqpSection{Addr: "main:5672"}}}}),
		sending("main", new(queue.Sender(nil))), sending("partner", new(queue.Sender(nil))),
	))
	assert.Equal(t, map[string]amqpSection{"main": {Addr: "main:5672"}, "partner": {}}, given)
}
