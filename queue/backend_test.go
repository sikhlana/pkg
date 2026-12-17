package queue_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/queue"
)

// Interface checks for the backends the package exports.
var (
	_ queue.Backend = (*queue.Memory)(nil)
	_ queue.Backend = (*queue.Local)(nil)
	_ queue.Sender  = (*queue.Producer)(nil)
)

func TestBackendUndeclaredMode(t *testing.T) {
	t.Parallel()

	err := buildErr(t, on(newFakeBackend(), queue.Config{Mode: "kafka"}, queue.ProvideLocal()))

	require.ErrorIs(t, err, queue.ErrUndeclared)
	assert.Contains(t, err.Error(), `mode "kafka"`)
	assert.Contains(t, err.Error(), "fake, local")
}

func TestBackendModeUnsetWithOneBackend(t *testing.T) {
	t.Parallel()

	got := make(chan order, 1)
	a := start(t,
		queue.Module,
		fx.Supply(queue.Config{}),
		queue.ProvideLocal(),
		queue.ProvideRunner(),
		handle("orders", func(_ context.Context, o order) error {
			got <- o

			return nil
		}),
	)

	require.NoError(t, a.Sender.Send(t.Context(), "orders", order{ID: 1}))
	assert.Equal(t, order{ID: 1}, <-got, "messages go through the local backend")
}

func TestBackendModeUnsetWithSeveralBackends(t *testing.T) {
	t.Parallel()

	err := buildErr(t, on(newFakeBackend(), queue.Config{Mode: ""}, queue.ProvideLocal()))

	require.ErrorIs(t, err, queue.ErrChoiceRequired)
	assert.Contains(t, err.Error(), "fake, local")
}

func TestBackendNone(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"", "local"} {
		t.Run("mode "+mode, func(t *testing.T) {
			t.Parallel()

			err := buildErr(t, queue.Module, fx.Supply(queue.Config{Mode: mode}))

			require.ErrorIs(t, err, queue.ErrNothingDeclared)
			assert.Contains(t, err.Error(), "queue")
		})
	}
}

func TestBackendDuplicateName(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	err := buildErr(t, on(f, queue.Config{}, queue.ProvideBackend(fakeMode, f.backend)))

	require.ErrorIs(t, err, queue.ErrDuplicateBackend)
	assert.Contains(t, err.Error(), `"fake"`)
}

func TestBackendInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "Memory", "a.b", "a:b", "a b", "ä"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := buildErr(t, queue.Module, fx.Supply(queue.Config{Mode: "local"}), queue.ProvideLocal(),
				queue.ProvideBackend(name, newFakeBackend().backend))

			require.ErrorIs(t, err, queue.ErrInvalidName)
		})
	}
}

func TestBackendUnselectedIsBuiltButNeverOpened(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	a := start(t, receiving(f, queue.Config{Mode: "local"}, queue.ProvideLocal(),
		handle("orders", func(_ context.Context, _ order) error { return nil })))

	require.NoError(t, a.Sender.Send(t.Context(), "orders", order{ID: 1}))
	a.stop()

	assert.Equal(t, int32(1), f.built.Load())
	assert.Empty(t, f.recorded(), "an unselected backend opens nothing")
}

func TestBackendBadModeFailsWithoutInjection(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()

	require.ErrorIs(
		t,
		fx.New(fx.NopLogger, queue.Module, fx.Supply(queue.Config{Mode: "kafka"}), queue.ProvideLocal()).Err(),
		queue.ErrUndeclared,
	)
	require.ErrorIs(t, fx.New(fx.NopLogger, on(f, queue.Config{}, queue.ProvideBackend(fakeMode, f.backend))).Err(),
		queue.ErrDuplicateBackend)

	app := fx.New(fx.NopLogger, on(f, queue.Config{}))

	require.NoError(t, app.Err())
	require.NoError(t, app.Start(t.Context()))
	require.NoError(t, app.Stop(t.Context()))
	assert.Empty(t, f.recorded(), "selecting opens nothing")
}
