package postgresclient_test

import (
	"io/fs"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/postgres/postgresclient"
)

// pools is what a test injects to reach the named pools, as an app would.
type pools struct {
	fx.In

	Orders *pgxpool.Pool `name:"postgresclient:client:orders" optional:"true"`
}

// provide provides the pool orders from spec, counting its constructor's calls in calls.
func provide(spec postgresclient.Spec, calls *atomic.Int32) fx.Option {
	return postgresclient.ProvideClient("orders", func() postgresclient.Spec {
		calls.Add(1)

		return spec
	})
}

// unreachable returns a Spec for a server that isn't listening.
func unreachable(t *testing.T) postgresclient.Spec {
	t.Helper()

	return postgresclient.Spec{
		Config:         postgresclient.Config{Host: "127.0.0.1", Port: closedPort(t), User: "app"},
		ConnectTimeout: time.Second,
	}
}

func TestProvideClientBuildsNothingNotInjected(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fxtest.New(t, postgresclient.Module, provide(unreachable(t), &calls))

	app.RequireStart().RequireStop()
	assert.Zero(t, calls.Load())
}

func TestProvideClientPingFailureNamesTheClient(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(
		fx.NopLogger,
		postgresclient.Module,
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

	spec := postgresclient.Spec{
		Config: postgresclient.Config{
			Host:     "db.internal",
			User:     "app",
			Password: fileURI[string](t.TempDir() + "/missing"),
		},
	}
	app := fx.New(
		fx.NopLogger,
		postgresclient.Module,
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
		postgresclient.Module,
		provide(unreachable(t), &calls),
		provide(unreachable(t), &calls),
	)

	require.Error(t, app.Err())
	assert.Zero(t, calls.Load())
}

func TestProvideClientRejectsAnInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "orders db", "orders:db", "ordérs", "Main", "main.replica"} {
		app := fx.New(
			fx.NopLogger,
			postgresclient.Module,
			postgresclient.ProvideClient(name, func() postgresclient.Spec { return postgresclient.Spec{} }),
		)

		require.ErrorIs(t, app.Err(), postgresclient.ErrInvalidName, name)
		assert.Contains(t, app.Err().Error(), name)
	}
}

func TestProvideClientAcceptsAValidName(t *testing.T) {
	t.Parallel()

	var got struct {
		fx.In

		Pool *pgxpool.Pool `name:"postgresclient:client:main-replica_2"`
	}

	app := fx.New(
		fx.NopLogger,
		postgresclient.Module,
		postgresclient.ProvideClient("main-replica_2", func() postgresclient.Spec {
			return postgresclient.Spec{Config: postgresclient.Config{Host: "db.internal", User: "app"}}
		}),
		fx.Populate(&got),
	)

	require.NoError(t, app.Err())
	t.Cleanup(got.Pool.Close)
}

func TestProvideClientChecksTheSettings(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	spec := unreachable(t)
	spec.ConnectTimeout = -time.Second

	app := fx.New(fx.NopLogger, postgresclient.Module, provide(spec, &calls), fx.Invoke(func(pools) {}))

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), `building client "orders"`)
	assert.Contains(t, app.Err().Error(), "Settings.ConnectTimeout")
}

func TestProvideClientRejectsAConstructorReturningTheConfig(t *testing.T) {
	t.Parallel()

	app := fx.New(
		fx.NopLogger,
		postgresclient.Module,
		postgresclient.ProvideClient("orders", func() postgresclient.Config { return postgresclient.Config{} }),
	)

	require.ErrorIs(t, app.Err(), postgresclient.ErrInvalidBuild)
	assert.Contains(t, app.Err().Error(), `"orders"`)
}

func TestProvideClientAcceptsAConstructorError(t *testing.T) {
	t.Parallel()

	app := fx.New(
		fx.NopLogger,
		postgresclient.Module,
		postgresclient.ProvideClient("orders", func() (postgresclient.Spec, error) {
			return postgresclient.Spec{}, fs.ErrPermission
		}),
		fx.Invoke(func(pools) {}),
	)

	require.ErrorIs(t, app.Err(), fs.ErrPermission)
}

func TestProvideClientForwardsAnnotations(t *testing.T) {
	t.Parallel()

	cfg := postgresclient.Config{Host: "db.internal", User: "app", Pool: postgresclient.PoolConfig{MaxConns: 3}}

	var got pools

	app := fx.New(
		fx.NopLogger,
		postgresclient.Module,
		fx.Supply(fx.Annotate(cfg, fx.ResultTags(`name:"orders"`))),
		postgresclient.ProvideClient("orders", func(c postgresclient.Config) postgresclient.Spec {
			return postgresclient.Spec{Config: c}
		}, fx.ParamTags(`name:"orders"`)),
		fx.Populate(&got),
	)

	require.NoError(t, app.Err())
	t.Cleanup(got.Orders.Close)

	assert.Equal(t, int32(3), got.Orders.Config().MaxConns)
}

func TestProvideClientClosesThePoolWhenStartFails(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	spec := unreachable(t)
	spec.Config.Pool.MinIdleConns = 2

	var got pools

	app := fx.New(fx.NopLogger, postgresclient.Module, provide(spec, &calls), fx.Populate(&got))

	require.Error(t, app.Start(t.Context()))
	require.ErrorContains(t, got.Orders.Ping(t.Context()), "closed pool", "a failed start closes what it built")
}
