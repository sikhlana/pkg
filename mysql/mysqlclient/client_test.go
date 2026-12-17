package mysqlclient_test

import (
	"database/sql"
	"io/fs"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/mysql/mysqlclient"
)

// pools is what a test injects to reach the named pools, as an app would.
type pools struct {
	fx.In

	Orders *sql.DB `name:"mysqlclient:client:orders" optional:"true"`
}

// provide provides the pool orders from spec, counting its constructor's calls in calls.
func provide(spec mysqlclient.Spec, calls *atomic.Int32) fx.Option {
	return mysqlclient.ProvideClient("orders", func() mysqlclient.Spec {
		calls.Add(1)

		return spec
	})
}

// unreachable returns a Spec for a server that isn't listening.
func unreachable(t *testing.T) mysqlclient.Spec {
	t.Helper()

	return mysqlclient.Spec{
		Config:         mysqlclient.Config{Host: "127.0.0.1", Port: closedPort(t)},
		ConnectTimeout: time.Second,
	}
}

func TestProvideClientBuildsNothingNotInjected(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fxtest.New(t, mysqlclient.Module, provide(unreachable(t), &calls))

	app.RequireStart().RequireStop()
	assert.Zero(t, calls.Load())
}

func TestProvideClientPingFailureNamesTheClient(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(
		fx.NopLogger,
		mysqlclient.Module,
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

	spec := mysqlclient.Spec{
		Config: mysqlclient.Config{
			Host:     "db.internal",
			User:     "app",
			Password: fileURI[string](t.TempDir() + "/missing"),
		},
	}
	app := fx.New(
		fx.NopLogger,
		mysqlclient.Module,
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
		mysqlclient.Module,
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
			mysqlclient.Module,
			mysqlclient.ProvideClient(name, func() mysqlclient.Spec { return mysqlclient.Spec{} }),
		)

		require.ErrorIs(t, app.Err(), mysqlclient.ErrInvalidName, name)
		assert.Contains(t, app.Err().Error(), name)
	}
}

func TestProvideClientAcceptsAValidName(t *testing.T) {
	t.Parallel()

	var got struct {
		fx.In

		DB *sql.DB `name:"mysqlclient:client:main-replica_2"`
	}

	app := fx.New(
		fx.NopLogger,
		mysqlclient.Module,
		mysqlclient.ProvideClient("main-replica_2", func() mysqlclient.Spec {
			return mysqlclient.Spec{Config: mysqlclient.Config{Host: "db.internal"}}
		}),
		fx.Populate(&got),
	)

	require.NoError(t, app.Err())
	t.Cleanup(func() { _ = got.DB.Close() })
}

func TestProvideClientChecksTheSettings(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	spec := unreachable(t)
	spec.ConnectTimeout = -time.Second

	app := fx.New(fx.NopLogger, mysqlclient.Module, provide(spec, &calls), fx.Invoke(func(pools) {}))

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), `building client "orders"`)
	assert.Contains(t, app.Err().Error(), "Settings.ConnectTimeout")
}

func TestProvideClientRejectsAConstructorReturningTheConfig(t *testing.T) {
	t.Parallel()

	app := fx.New(
		fx.NopLogger,
		mysqlclient.Module,
		mysqlclient.ProvideClient("orders", func() mysqlclient.Config { return mysqlclient.Config{} }),
	)

	require.ErrorIs(t, app.Err(), mysqlclient.ErrInvalidBuild)
	assert.Contains(t, app.Err().Error(), `"orders"`)
}

func TestProvideClientAcceptsAConstructorError(t *testing.T) {
	t.Parallel()

	app := fx.New(
		fx.NopLogger,
		mysqlclient.Module,
		mysqlclient.ProvideClient("orders", func() (mysqlclient.Spec, error) {
			return mysqlclient.Spec{}, fs.ErrPermission
		}),
		fx.Invoke(func(pools) {}),
	)

	require.ErrorIs(t, app.Err(), fs.ErrPermission)
}

func TestProvideClientForwardsAnnotations(t *testing.T) {
	t.Parallel()

	cfg := mysqlclient.Config{Host: "db.internal", User: "app", Pool: mysqlclient.PoolConfig{MaxConns: 3}}

	var got pools

	app := fx.New(
		fx.NopLogger,
		mysqlclient.Module,
		fx.Supply(fx.Annotate(cfg, fx.ResultTags(`name:"orders"`))),
		mysqlclient.ProvideClient("orders", func(c mysqlclient.Config) mysqlclient.Spec {
			return mysqlclient.Spec{Config: c}
		}, fx.ParamTags(`name:"orders"`)),
		fx.Populate(&got),
	)

	require.NoError(t, app.Err())
	t.Cleanup(func() { _ = got.Orders.Close() })

	assert.Equal(t, 3, got.Orders.Stats().MaxOpenConnections)
}

func TestProvideClientClosesThePoolWhenStartFails(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	spec := unreachable(t)

	var got pools

	app := fx.New(fx.NopLogger, mysqlclient.Module, provide(spec, &calls), fx.Populate(&got))

	require.Error(t, app.Start(t.Context()))
	require.ErrorContains(
		t,
		got.Orders.PingContext(t.Context()),
		"database is closed",
		"a failed start closes what it built",
	)
}
