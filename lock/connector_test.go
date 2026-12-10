package lock_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/lock"
)

// Interface checks for the connectors the package exports.
var (
	_ lock.Connector = (*lock.Local)(nil)
	_ lock.Store     = (*lock.Local)(nil)
)

func TestConnectorUnknownMode(t *testing.T) {
	t.Parallel()

	err := fx.New(fx.NopLogger, lock.Module, fx.Supply(lock.Config{Mode: "etcd"})).Err()

	require.ErrorIs(t, err, lock.ErrUnknownMode)
	assert.Contains(t, err.Error(), `"etcd"`)
	assert.Contains(t, err.Error(), "registered: local")
}

func TestConnectorEmptyMode(t *testing.T) {
	t.Parallel()

	err := fx.New(fx.NopLogger, lock.Module, fx.Supply(lock.Config{})).Err()

	require.ErrorIs(t, err, lock.ErrUnknownMode)
}

func TestConnectorDuplicateName(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	conn := NewMockConnector(ctrl)

	err := fx.New(fx.NopLogger, lock.Module, fx.Supply(lock.Config{Mode: "local"}),
		lock.ProvideConnector("local", func() lock.Connector { return conn })).Err()

	require.ErrorIs(t, err, lock.ErrDuplicateConnector)
	assert.Contains(t, err.Error(), `"local"`)
}

func TestConnectorInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "a:b", "a b", "ä"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			conn := NewMockConnector(ctrl)

			err := fx.New(fx.NopLogger, lock.Module, fx.Supply(lock.Config{Mode: "local"}),
				lock.ProvideConnector(name, func() lock.Connector { return conn })).Err()

			require.ErrorIs(t, err, lock.ErrInvalidName)
		})
	}
}

// dormantConfig is the config section of a connector the mode doesn't select.
type dormantConfig struct {
	Addr string
}

func TestConnectorUnselectedStaysDormant(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	conn := NewMockConnector(ctrl)
	built := false

	app := fxtest.New(t,
		lock.Module,
		fx.Supply(lock.Config{Mode: "local"}, dormantConfig{}),
		lock.ProvideConnector("dormant", func(dormantConfig) lock.Connector {
			built = true

			return conn
		}),
		fx.Invoke(func(*lock.Locker) {}),
	)

	app.RequireStart()
	app.RequireStop()

	assert.True(t, built, "every registered connector is built")
}

func TestConnectorSelectedByMode(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	conn := NewMockConnector(ctrl)
	store := NewMockStore(ctrl)

	conn.EXPECT().Open(gomock.Any()).Return(store, nil)
	store.EXPECT().Close(gomock.Any()).Return(nil)

	app := fxtest.New(t,
		lock.Module,
		fx.Supply(lock.Config{Mode: "mock"}),
		lock.ProvideConnector("mock", func() lock.Connector { return conn }),
		fx.Invoke(func(*lock.Locker) {}),
	)

	app.RequireStart()
	app.RequireStop()
}
