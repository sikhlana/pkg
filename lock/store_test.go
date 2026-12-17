package lock_test

import (
	"testing"
	"time"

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

	err := fx.New(fx.NopLogger, lock.Module, lock.ProvideLocal(), fx.Supply(lock.Config{Mode: "etcd"})).Err()

	require.ErrorIs(t, err, lock.ErrUndeclared)
	assert.Contains(t, err.Error(), `"etcd"`)
	assert.Contains(t, err.Error(), "declared: local")
}

func TestStoreOnlyRegisteredNeedsNoMode(t *testing.T) {
	t.Parallel()

	var locker *lock.Locker

	app := fxtest.New(t, lock.Module, lock.ProvideLocal(), fx.Supply(lock.Config{}), fx.Populate(&locker))

	app.RequireStart()
	defer app.RequireStop()

	ok, err := locker.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.True(t, ok)

	ok, err = locker.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.False(t, ok, "the local store keeps the first lease")
}

func TestStoreSeveralAndNoMode(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))

	err := fx.New(fx.NopLogger, lock.Module, lock.ProvideLocal(), fx.Supply(lock.Config{}),
		lock.ProvideStore("redis", func() lock.Store { return store })).Err()

	require.ErrorIs(t, err, lock.ErrChoiceRequired)
	assert.Contains(t, err.Error(), "declared: local, redis")
}

func TestStoreNoneRegistered(t *testing.T) {
	t.Parallel()

	for name, cfg := range map[string]lock.Config{"mode local": {Mode: "local"}, "no mode": {}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := fx.New(fx.NopLogger, lock.Module, fx.Supply(cfg)).Err()

			require.ErrorIs(t, err, lock.ErrNothingDeclared)
			assert.Contains(t, err.Error(), "lock")
		})
	}
}

func TestStoreDuplicateName(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))

	err := fx.New(fx.NopLogger, lock.Module, lock.ProvideLocal(), fx.Supply(lock.Config{Mode: "local"}),
		lock.ProvideStore("local", func() lock.Store { return store })).Err()

	require.ErrorIs(t, err, lock.ErrDuplicateStore)
	assert.Contains(t, err.Error(), `"local"`)
}

func TestStoreInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "a:b", "a b", "ä", "Redis", "redis.eu"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			store := NewMockStore(gomock.NewController(t))

			err := fx.New(fx.NopLogger, lock.Module, lock.ProvideLocal(), fx.Supply(lock.Config{Mode: "local"}),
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
		lock.ProvideLocal(),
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
