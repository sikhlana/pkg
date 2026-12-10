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

// Interface check for the store the package exports.
var _ lock.Store = (*lock.Local)(nil)

func TestStoreUnknownMode(t *testing.T) {
	t.Parallel()

	err := fx.New(fx.NopLogger, lock.Module, fx.Supply(lock.Config{Mode: "etcd"})).Err()

	require.ErrorIs(t, err, lock.ErrUnknownMode)
	assert.Contains(t, err.Error(), `"etcd"`)
	assert.Contains(t, err.Error(), "registered: local")
}

func TestStoreEmptyMode(t *testing.T) {
	t.Parallel()

	err := fx.New(fx.NopLogger, lock.Module, fx.Supply(lock.Config{})).Err()

	require.ErrorIs(t, err, lock.ErrUnknownMode)
}

func TestStoreDuplicateName(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))

	err := fx.New(fx.NopLogger, lock.Module, fx.Supply(lock.Config{Mode: "local"}),
		lock.ProvideStore("local", func() lock.Store { return store })).Err()

	require.ErrorIs(t, err, lock.ErrDuplicateStore)
	assert.Contains(t, err.Error(), `"local"`)
}

func TestStoreInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "a:b", "a b", "ä"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			store := NewMockStore(gomock.NewController(t))

			err := fx.New(fx.NopLogger, lock.Module, fx.Supply(lock.Config{Mode: "local"}),
				lock.ProvideStore(name, func() lock.Store { return store })).Err()

			require.ErrorIs(t, err, lock.ErrInvalidName)
		})
	}
}

// dormantConfig is the config section of a store the mode doesn't select.
type dormantConfig struct {
	Addr string
}

func TestStoreUnselectedStaysDormant(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))
	built := false

	app := fxtest.New(t,
		lock.Module,
		fx.Supply(lock.Config{Mode: "local"}, dormantConfig{}),
		lock.ProvideStore("dormant", func(dormantConfig) lock.Store {
			built = true

			return store
		}),
		fx.Invoke(func(*lock.Locker) {}),
	)

	app.RequireStart()
	app.RequireStop()

	assert.True(t, built, "every registered store is built")
}

func TestStoreSelectedByMode(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))

	store.EXPECT().Open(gomock.Any()).Return(nil)
	store.EXPECT().Close(gomock.Any()).Return(nil)

	app := fxtest.New(t,
		lock.Module,
		fx.Supply(lock.Config{Mode: "mock"}),
		lock.ProvideStore("mock", func() lock.Store { return store }),
		fx.Invoke(func(*lock.Locker) {}),
	)

	app.RequireStart()
	app.RequireStop()
}
