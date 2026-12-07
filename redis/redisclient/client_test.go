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

// provide provides the pool orders from cfg, counting its constructor's calls in calls.
func provide(cfg redisclient.Config, calls *atomic.Int32) fx.Option {
	return redisclient.ProvideClient("orders", func() redisclient.Config {
		calls.Add(1)

		return cfg
	})
}

// unreachable returns a Config for a server that isn't listening.
func unreachable(t *testing.T) redisclient.Config {
	t.Helper()

	return redisclient.Config{
		Topology:       redisclient.Topology{Addrs: []string{"127.0.0.1:" + strconv.Itoa(closedPort(t))}},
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

	cfg := redisclient.Config{
		Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}},
		Password: fileURI[string](t.TempDir() + "/missing"),
	}
	app := fx.New(
		fx.NopLogger,
		redisclient.Module,
		provide(cfg, &calls),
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

	for _, name := range []string{"", "orders db", "orders:db", "ordérs"} {
		app := fx.New(
			fx.NopLogger,
			redisclient.Module,
			redisclient.ProvideClient(name, func() redisclient.Config { return redisclient.Config{} }),
		)

		require.ErrorIs(t, app.Err(), redisclient.ErrInvalidName, name)
		assert.Contains(t, app.Err().Error(), name)
	}
}

func TestProvideClientAcceptsAConstructorError(t *testing.T) {
	t.Parallel()

	app := fx.New(
		fx.NopLogger,
		redisclient.Module,
		redisclient.ProvideClient("orders", func() (redisclient.Config, error) {
			return redisclient.Config{}, fs.ErrPermission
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
		redisclient.ProvideClient("orders", func() redisclient.Config {
			return redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}}}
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
		redisclient.ProvideClient("orders", func(c redisclient.Config) redisclient.Config {
			return c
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

	cfg := unreachable(t)
	cfg.Pool.MinIdleConns = 2

	var got pools

	app := fx.New(fx.NopLogger, redisclient.Module, provide(cfg, &calls), fx.Populate(&got))

	require.Error(t, app.Start(t.Context()))
	require.ErrorContains(
		t,
		got.Orders.Ping(t.Context()).Err(),
		"client is closed",
		"a failed start closes what it built",
	)
}
