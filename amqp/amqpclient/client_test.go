package amqpclient_test

import (
	"context"
	"io/fs"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wagslane/go-rabbitmq"
	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
)

// conns is what a test injects to reach the named connections, as an app would.
type conns struct {
	fx.In

	Orders *rabbitmq.Conn `name:"amqpclient:client:orders" optional:"true"`
}

// provide provides the connection orders from spec, counting its constructor's calls in calls.
func provide(spec amqpclient.Spec, calls *atomic.Int32) fx.Option {
	return amqpclient.ProvideClient("orders", func() amqpclient.Spec {
		calls.Add(1)

		return spec
	})
}

// unreachable returns a Spec for a broker that isn't listening.
func unreachable(t *testing.T) amqpclient.Spec {
	t.Helper()

	return amqpclient.Spec{
		Config:         amqpclient.Config{Addrs: []string{refusingAddr(t)}, User: "orders"},
		ConnectTimeout: time.Second,
	}
}

func TestProvideClientBuildsNothingNotInjected(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fxtest.New(t, amqpclient.Module, provide(unreachable(t), &calls))

	app.RequireStart().RequireStop()
	assert.Zero(t, calls.Load())
}

func TestProvideClientBuildFailureNamesTheClient(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	spec := unreachable(t)
	app := fx.New(
		fx.NopLogger,
		amqpclient.Module,
		provide(spec, &calls),
		fx.Invoke(func(conns) {}),
	)

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), `building client "orders"`)
	assert.Contains(t, app.Err().Error(), spec.Config.Addrs[0])
}

func TestProvideClientTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(
		fx.NopLogger,
		amqpclient.Module,
		provide(unreachable(t), &calls),
		provide(unreachable(t), &calls),
	)

	require.Error(t, app.Err())
	assert.Zero(t, calls.Load())
}

func TestProvideClientRejectsAnInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "orders queue", "orders:queue", "ordérs", "Orders", "orders.events"} {
		app := fx.New(
			fx.NopLogger,
			amqpclient.Module,
			amqpclient.ProvideClient(name, func() amqpclient.Spec { return amqpclient.Spec{} }),
		)

		require.ErrorIs(t, app.Err(), amqpclient.ErrInvalidName, name)
		assert.Contains(t, app.Err().Error(), name)
	}
}

func TestProvideClientAcceptsAValidName(t *testing.T) {
	t.Parallel()

	var got struct {
		fx.In

		Conn *rabbitmq.Conn `name:"amqpclient:client:orders-2_eu"`
	}

	app := fxtest.New(t,
		amqpclient.Module,
		amqpclient.ProvideClient("orders-2_eu", func() amqpclient.Spec {
			return amqpclient.Spec{Config: amqpclient.Config{Addrs: []string{fakeBroker(t)}, User: "orders"}}
		}),
		fx.Populate(&got),
	)

	app.RequireStart().RequireStop()
	assert.True(t, got.Conn.IsClosed())
}

func TestProvideClientChecksTheSettings(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	spec := unreachable(t)
	spec.ConnectTimeout = -time.Second

	app := fx.New(fx.NopLogger, amqpclient.Module, provide(spec, &calls), fx.Invoke(func(conns) {}))

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), `building client "orders"`)
	assert.Contains(t, app.Err().Error(), "Settings.ConnectTimeout")
}

func TestProvideClientRejectsAConstructorReturningTheConfig(t *testing.T) {
	t.Parallel()

	app := fx.New(
		fx.NopLogger,
		amqpclient.Module,
		amqpclient.ProvideClient("orders", func() amqpclient.Config { return amqpclient.Config{} }),
	)

	require.ErrorIs(t, app.Err(), amqpclient.ErrInvalidBuild)
	assert.Contains(t, app.Err().Error(), `"orders"`)
}

func TestProvideClientAcceptsAConstructorError(t *testing.T) {
	t.Parallel()

	app := fx.New(
		fx.NopLogger,
		amqpclient.Module,
		amqpclient.ProvideClient("orders", func() (amqpclient.Spec, error) {
			return amqpclient.Spec{}, fs.ErrPermission
		}),
		fx.Invoke(func(conns) {}),
	)

	require.ErrorIs(t, app.Err(), fs.ErrPermission)
}

func TestProvideClientClosesOnStop(t *testing.T) {
	t.Parallel()

	var (
		calls atomic.Int32
		got   conns
	)

	app := fxtest.New(t,
		amqpclient.Module,
		provide(amqpclient.Spec{Config: amqpclient.Config{Addrs: []string{fakeBroker(t)}, User: "orders"}}, &calls),
		fx.Populate(&got),
	)

	require.NotNil(t, got.Orders)
	assert.False(t, got.Orders.IsClosed(), "connected as it's built, before start")

	app.RequireStart().RequireStop()
	assert.True(t, got.Orders.IsClosed())
	assert.Equal(t, int32(1), calls.Load())
}

func TestProvideClientStopGivesUpWhenItsContextEnds(t *testing.T) {
	t.Parallel()

	var (
		calls          atomic.Int32
		got            conns
		stopLoggedName atomic.Bool
	)

	app := fx.New(
		fx.WithLogger(func() fxevent.Logger {
			return eventFunc(func(e fxevent.Event) {
				if stopped, ok := e.(*fxevent.OnStopExecuted); ok && stopped.Err != nil &&
					strings.Contains(stopped.Err.Error(), `closing client "orders"`) {
					stopLoggedName.Store(true)
				}
			})
		}),
		amqpclient.Module,
		provide(amqpclient.Spec{Config: amqpclient.Config{Addrs: []string{fakeBroker(t)}, User: "orders"}}, &calls),
		fx.Populate(&got),
	)
	require.NoError(t, app.Err())
	require.NoError(t, app.Start(t.Context()))

	// Closed by its user, against the README's advice, the library's second close blocks for good.
	require.NoError(t, got.Orders.Close())

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := app.Stop(ctx)

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 2*time.Second, "a blocked close doesn't hang stop")
	// fx gives up at the deadline whatever a hook does; the hook returning, rather than blocking for good, is what
	// lets fx record its failure.
	assert.Eventually(t, stopLoggedName.Load, time.Second, 10*time.Millisecond, "the stop failure names the client")
}

// eventFunc is an fxevent.Logger that calls itself with each event.
type eventFunc func(fxevent.Event)

// LogEvent calls the function.
func (f eventFunc) LogEvent(e fxevent.Event) {
	f(e)
}
