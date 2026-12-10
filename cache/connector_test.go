package cache_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/cache"
)

// Interface checks for the connectors the package exports.
var (
	_ cache.Connector = (*cache.Memory)(nil)
	_ cache.Store     = (*cache.Memory)(nil)
	_ cache.Connector = cache.Discard{}
	_ cache.Store     = cache.Discard{}
)

func TestConnectorUnknownMode(t *testing.T) {
	t.Parallel()

	err := fx.New(fx.NopLogger, cache.Module, fx.Supply(cache.Config{Mode: "etcd"})).Err()

	require.ErrorIs(t, err, cache.ErrUnknownMode)
	assert.Contains(t, err.Error(), `"etcd"`)
	assert.Contains(t, err.Error(), "registered: discard, memory")
}

func TestConnectorEmptyMode(t *testing.T) {
	t.Parallel()

	err := fx.New(fx.NopLogger, cache.Module, fx.Supply(cache.Config{})).Err()

	require.ErrorIs(t, err, cache.ErrUnknownMode)
}

func TestConnectorDuplicateName(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	conn := NewMockConnector(ctrl)

	err := fx.New(fx.NopLogger, cache.Module, fx.Supply(cache.Config{Mode: "memory"}),
		cache.ProvideConnector("memory", func() cache.Connector { return conn })).Err()

	require.ErrorIs(t, err, cache.ErrDuplicateConnector)
	assert.Contains(t, err.Error(), `"memory"`)
}

func TestConnectorInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "a:b", "a b", "ä"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			conn := NewMockConnector(ctrl)

			err := fx.New(fx.NopLogger, cache.Module, fx.Supply(cache.Config{Mode: "memory"}),
				cache.ProvideConnector(name, func() cache.Connector { return conn })).Err()

			require.ErrorIs(t, err, cache.ErrInvalidName)
		})
	}
}

func TestConnectorSelectedByMode(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	conn := NewMockConnector(ctrl)
	store := NewMockStore(ctrl)

	conn.EXPECT().Open(gomock.Any()).Return(store, nil)
	store.EXPECT().Close(gomock.Any()).Return(nil)

	app := fxtest.New(t,
		cache.Module,
		fx.Supply(cache.Config{Mode: "mock"}),
		cache.ProvideConnector("mock", func() cache.Connector { return conn }),
		fx.Invoke(func(*cache.Cache) {}),
	)

	app.RequireStart()
	app.RequireStop()
}

func TestConnectorBuiltIns(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"memory", "discard"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()

			var c *cache.Cache

			app := fxtest.New(t, cache.Module, fx.Supply(cache.Config{Mode: mode}), fx.Populate(&c))

			app.RequireStart()
			defer app.RequireStop()

			require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))

			_, found, err := cache.Get[string](t.Context(), c, "k")
			require.NoError(t, err)
			assert.Equal(t, mode == "memory", found)
		})
	}
}

func TestConnectorLayeredOpensOverTheStoreBeneath(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	layer := NewMockLayered(ctrl)
	under := NewMockConnector(ctrl)
	layerStore := NewMockStore(ctrl)
	underStore := NewMockStore(ctrl)

	layer.EXPECT().Under().Return("beneath").AnyTimes()
	gomock.InOrder(
		under.EXPECT().Open(gomock.Any()).Return(underStore, nil),
		layer.EXPECT().OpenOver(gomock.Any(), underStore).Return(layerStore, nil),
		layerStore.EXPECT().Close(gomock.Any()).Return(nil),
		underStore.EXPECT().Close(gomock.Any()).Return(nil),
	)

	app := fxtest.New(t,
		cache.Module,
		fx.Supply(cache.Config{Mode: "layer"}),
		cache.ProvideConnector("layer", func() cache.Layered { return layer }),
		cache.ProvideConnector("beneath", func() cache.Connector { return under }),
		fx.Invoke(func(*cache.Cache) {}),
	)

	app.RequireStart()
	app.RequireStop()
}

func TestConnectorLayeredOverMemory(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	layer := NewMockLayered(ctrl)
	layerStore := NewMockStore(ctrl)

	layer.EXPECT().Under().Return("memory").AnyTimes()
	layer.EXPECT().OpenOver(gomock.Any(), gomock.AssignableToTypeOf(&cache.Memory{})).Return(layerStore, nil)
	layerStore.EXPECT().Close(gomock.Any()).Return(nil)

	app := fxtest.New(t,
		cache.Module,
		fx.Supply(cache.Config{Mode: "layer"}),
		cache.ProvideConnector("layer", func() cache.Layered { return layer }),
		fx.Invoke(func(*cache.Cache) {}),
	)

	app.RequireStart()
	app.RequireStop()
}

func TestConnectorLayeredOverUnknown(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	layer := NewMockLayered(ctrl)

	layer.EXPECT().Under().Return("redis").AnyTimes()

	err := fx.New(fx.NopLogger,
		cache.Module,
		fx.Supply(cache.Config{Mode: "layer"}),
		cache.ProvideConnector("layer", func() cache.Layered { return layer }),
	).Err()

	require.ErrorIs(t, err, cache.ErrUnknownMode)
	assert.Contains(t, err.Error(), `"redis"`)
	assert.Contains(t, err.Error(), "registered: discard, layer, memory")
}

func TestConnectorLayeredOverLayered(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	top := NewMockLayered(ctrl)
	middle := NewMockLayered(ctrl)

	top.EXPECT().Under().Return("middle").AnyTimes()
	middle.EXPECT().Under().Return("memory").AnyTimes()

	err := fx.New(fx.NopLogger,
		cache.Module,
		fx.Supply(cache.Config{Mode: "top"}),
		cache.ProvideConnector("top", func() cache.Layered { return top }),
		cache.ProvideConnector("middle", func() cache.Layered { return middle }),
	).Err()

	require.ErrorIs(t, err, cache.ErrLayeredUnder)
}

func TestConnectorLayeredFailureClosesTheStoreBeneath(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	layer := NewMockLayered(ctrl)
	under := NewMockConnector(ctrl)
	underStore := NewMockStore(ctrl)

	layer.EXPECT().Under().Return("beneath").AnyTimes()
	under.EXPECT().Open(gomock.Any()).Return(underStore, nil)
	layer.EXPECT().OpenOver(gomock.Any(), underStore).Return(nil, errStore)
	underStore.EXPECT().Close(gomock.Any()).Return(nil)

	lc := fxtest.NewLifecycle(t)
	_, err := cache.New(cache.Params{Lifecycle: lc, Connector: layer, Under: under})
	require.NoError(t, err)

	require.ErrorIs(t, lc.Start(t.Context()), errStore)
}

func TestConnectorLayeredWithoutUnder(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	layer := NewMockLayered(ctrl)

	layer.EXPECT().Under().Return("beneath").AnyTimes()

	lc := fxtest.NewLifecycle(t)
	_, err := cache.New(cache.Params{Lifecycle: lc, Connector: layer})
	require.NoError(t, err)

	require.ErrorIs(t, lc.Start(t.Context()), cache.ErrUnknownMode)
}

func TestConnectorUnselectedStaysDormant(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	conn := NewMockConnector(ctrl)
	built := false

	app := fxtest.New(t,
		cache.Module,
		fx.Supply(cache.Config{Mode: "memory"}),
		cache.ProvideConnector("dormant", func() cache.Connector {
			built = true

			return conn
		}),
		fx.Invoke(func(*cache.Cache) {}),
	)

	app.RequireStart()
	app.RequireStop()

	assert.True(t, built, "every registered connector is built")
}

func TestConnectorNegativeBudgetOutsideMemoryModeStarts(t *testing.T) {
	t.Parallel()

	app := fxtest.New(t,
		cache.Module,
		fx.Supply(cache.Config{Mode: "discard", Memory: cache.MemoryConfig{MaxBytes: -1}}),
		fx.Invoke(func(*cache.Cache) {}),
	)

	app.RequireStart()
	app.RequireStop()
}
