package queue_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/queue"
)

// Interface checks for the connectors the package exports.
var (
	_ queue.Connector = (*queue.Memory)(nil)
	_ queue.Connector = (*queue.Local)(nil)
	_ queue.Sender    = (*queue.Producer)(nil)
)

func TestConnectorUnknownMode(t *testing.T) {
	t.Parallel()

	err := buildErr(t, on(newFakeConn(), queue.Config{Mode: "kafka"}))

	require.ErrorIs(t, err, queue.ErrUnknownMode)
	assert.Contains(t, err.Error(), `"kafka"`)
	assert.Contains(t, err.Error(), "fake, local")
}

func TestConnectorEmptyMode(t *testing.T) {
	t.Parallel()

	err := buildErr(t, queue.Module, fx.Supply(queue.Config{}))

	require.ErrorIs(t, err, queue.ErrUnknownMode)
}

func TestConnectorDuplicateName(t *testing.T) {
	t.Parallel()

	f := newFakeConn()
	err := buildErr(t, on(f, queue.Config{}, queue.ProvideConnector(fakeMode, f.connector)))

	require.ErrorIs(t, err, queue.ErrDuplicateConnector)
	assert.Contains(t, err.Error(), `"fake"`)
}

func TestConnectorInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "a:b", "a b", "ä"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := buildErr(t, queue.Module, fx.Supply(queue.Config{Mode: "local"}),
				queue.ProvideConnector(name, newFakeConn().connector))

			require.ErrorIs(t, err, queue.ErrInvalidName)
		})
	}
}

func TestConnectorUnselectedIsBuiltButNeverOpened(t *testing.T) {
	t.Parallel()

	f := newFakeConn()
	a := start(t, receiving(f, queue.Config{Mode: "local"},
		handle("orders", func(_ context.Context, _ order) error { return nil })))

	require.NoError(t, a.Sender.Send(t.Context(), "orders", order{ID: 1}))
	a.stop()

	assert.Equal(t, int32(1), f.built.Load())
	assert.Empty(t, f.recorded(), "an unselected connector opens nothing")
}

func TestConnectorBadModeFailsWithoutInjection(t *testing.T) {
	t.Parallel()

	f := newFakeConn()

	require.ErrorIs(t, fx.New(fx.NopLogger, queue.Module, fx.Supply(queue.Config{Mode: "kafka"})).Err(),
		queue.ErrUnknownMode)
	require.ErrorIs(t, fx.New(fx.NopLogger, on(f, queue.Config{}, queue.ProvideConnector(fakeMode, f.connector))).Err(),
		queue.ErrDuplicateConnector)

	app := fx.New(fx.NopLogger, on(f, queue.Config{}))

	require.NoError(t, app.Err())
	require.NoError(t, app.Start(t.Context()))
	require.NoError(t, app.Stop(t.Context()))
	assert.Empty(t, f.recorded(), "selecting opens nothing")
}
