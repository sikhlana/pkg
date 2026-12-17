package redisclient_test

import (
	"io/fs"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/redis/redisclient"
)

// pools is what a test injects to reach the named pools, as an app would.
type pools struct {
	fx.In

	Orders redis.UniversalClient `name:"redisclient:client:orders" optional:"true"`
}

// provide provides the pool orders from spec, counting its constructor's calls in calls.
func provide(spec redisclient.Spec, calls *atomic.Int32) fx.Option {
	return redisclient.ProvideClient("orders", func() redisclient.Spec {
		calls.Add(1)

		return spec
	})
}

// unreachable returns a Spec for a server that isn't listening.
func unreachable(t *testing.T) redisclient.Spec {
	t.Helper()

	return redisclient.Spec{
		Config: redisclient.Config{
			Topology: redisclient.Topology{Addrs: []string{"127.0.0.1:" + strconv.Itoa(closedPort(t))}},
		},
		ConnectTimeout: time.Second,
	}
}

func TestProvideClientBuildsNothingNotInjected(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fxtest.New(t, redisclient.Module, provide(unreachable(t), &calls))

	app.RequireStart().RequireStop()
	assert.Zero(t, calls.Load())
}

func TestProvideClientPingFailureNamesTheClient(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(
		fx.NopLogger,
		redisclient.Module,
		provide(unreachable(t), &calls),
		fx.Invoke(func(pools) {}),
	)

	err := app.Start(t.Context())

	require.Error(t, err)
	assert.Contains(t, err.Error(), `pinging client "orders"`)
	assert.Contains(t, err.Error(), "127.0.0.1")
}

func TestProvideClientBuildFailureNamesTheClient(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	spec := redisclient.Spec{Config: redisclient.Config{
		Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}},
		Password: fileURI[string](t.TempDir() + "/missing"),
	}}
	app := fx.New(
		fx.NopLogger,
		redisclient.Module,
		provide(spec, &calls),
		fx.Invoke(func(pools) {}),
	)

	require.ErrorIs(t, app.Err(), fs.ErrNotExist)
	assert.Contains(t, app.Err().Error(), `building client "orders"`)
}

func TestProvideClientTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(
		fx.NopLogger,
		redisclient.Module,
		provide(unreachable(t), &calls),
		provide(unreachable(t), &calls),
	)

	require.Error(t, app.Err())
	assert.Zero(t, calls.Load())
}

func TestProvideClientRejectsAnInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "orders db", "orders:db", "ordérs", "Cache", "cache.primary"} {
		app := fx.New(
			fx.NopLogger,
			redisclient.Module,
			redisclient.ProvideClient(name, func() redisclient.Spec { return redisclient.Spec{} }),
		)

		require.ErrorIs(t, app.Err(), redisclient.ErrInvalidName, name)
		assert.Contains(t, app.Err().Error(), name)
	}
}

func TestProvideClientAcceptsAValidName(t *testing.T) {
	t.Parallel()

	var got struct {
		fx.In

		Client redis.UniversalClient `name:"redisclient:client:cache-2_eu"`
	}

	app := fx.New(
		fx.NopLogger,
		redisclient.Module,
		redisclient.ProvideClient("cache-2_eu", func() redisclient.Spec {
			return redisclient.Spec{
				Config: redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}}},
			}
		}),
		fx.Populate(&got),
	)

	require.NoError(t, app.Err())
	t.Cleanup(func() { _ = got.Client.Close() })
}

func TestProvideClientChecksTheSettings(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	spec := unreachable(t)
	spec.ConnectTimeout = -time.Second

	app := fx.New(fx.NopLogger, redisclient.Module, provide(spec, &calls), fx.Invoke(func(pools) {}))

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), `building client "orders"`)
	assert.Contains(t, app.Err().Error(), "Settings.ConnectTimeout")
}

func TestProvideClientRejectsAConstructorReturningTheConfig(t *testing.T) {
	t.Parallel()

	app := fx.New(
		fx.NopLogger,
		redisclient.Module,
		redisclient.ProvideClient("orders", func() redisclient.Config { return redisclient.Config{} }),
	)

	require.ErrorIs(t, app.Err(), redisclient.ErrInvalidBuild)
	assert.Contains(t, app.Err().Error(), `"orders"`)
}

func TestProvideClientAcceptsAConstructorError(t *testing.T) {
	t.Parallel()

	app := fx.New(
		fx.NopLogger,
		redisclient.Module,
		redisclient.ProvideClient("orders", func() (redisclient.Spec, error) {
			return redisclient.Spec{}, fs.ErrPermission
		}),
		fx.Invoke(func(pools) {}),
	)

	require.ErrorIs(t, app.Err(), fs.ErrPermission)
}

func TestProvideClientWorksWithoutModule(t *testing.T) {
	t.Parallel()

	var got pools

	app := fx.New(
		fx.NopLogger,
		fx.Provide(redisclient.NewProvider),
		redisclient.ProvideClient("orders", func() redisclient.Spec {
			return redisclient.Spec{
				Config: redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}}},
			}
		}),
		fx.Populate(&got),
	)

	require.NoError(t, app.Err())
	t.Cleanup(func() { _ = got.Orders.Close() })
}

func TestProvideClientForwardsAnnotations(t *testing.T) {
	t.Parallel()

	cfg := redisclient.Config{
		Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}},
		Pool:     redisclient.PoolConfig{MaxConns: 3},
	}

	var got pools

	app := fx.New(
		fx.NopLogger,
		redisclient.Module,
		fx.Supply(fx.Annotate(cfg, fx.ResultTags(`name:"orders"`))),
		redisclient.ProvideClient("orders", func(c redisclient.Config) redisclient.Spec {
			return redisclient.Spec{Config: c}
		}, fx.ParamTags(`name:"orders"`)),
		fx.Populate(&got),
	)

	require.NoError(t, app.Err())
	t.Cleanup(func() { _ = got.Orders.Close() })

	assert.Equal(t, 3, got.Orders.(*redis.Client).Options().PoolSize)
}

func TestProvideClientClosesTheClientWhenStartFails(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	spec := unreachable(t)
	spec.Config.Pool.MinIdleConns = 2

	var got pools

	app := fx.New(fx.NopLogger, redisclient.Module, provide(spec, &calls), fx.Populate(&got))

	require.Error(t, app.Start(t.Context()))
	require.ErrorContains(
		t,
		got.Orders.Ping(t.Context()).Err(),
		"client is closed",
		"a failed start closes what it built",
	)
}
