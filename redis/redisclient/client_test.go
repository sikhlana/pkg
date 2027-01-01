package redisclient_test

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric"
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

// mute returns the address of a server that accepts connections and never answers.
func mute(t *testing.T) string {
	t.Helper()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	return ln.Addr().String()
}

func TestProvideClientWhoseServerNeverAnswersNamesTheClient(t *testing.T) {
	t.Parallel()

	errLost := errors.New("no way out")
	silent := &failing{fail: func(ctx context.Context) error {
		<-ctx.Done()

		return errLost
	}}
	server := mute(t)

	requiresLastDial := func(t *testing.T, err error) {
		t.Helper()

		require.ErrorIs(t, err, errLost, "the last dial's own error")
		require.ErrorContains(t, err, "dialer private")
		require.ErrorContains(t, err, "redis.invalid:6379")
	}

	tests := map[string]struct {
		cfg      redisclient.Config
		requires func(t *testing.T, err error)
	}{
		"a dialer that never answers": {
			cfg:      privately("redis.invalid:6379"),
			requires: requiresLastDial,
		},
		"a cluster behind a dialer that never answers": {
			cfg:      privately("redis.invalid:6379", "redis.invalid:6379", "redis.invalid:6379", "redis.invalid:6379"),
			requires: requiresLastDial,
		},
		"an address that never answers": {
			// Nothing has this address, by RFC 5737.
			cfg: redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"192.0.2.1:6379"}}},
			requires: func(t *testing.T, err error) {
				t.Helper()

				dialErr, isOpErr := errors.AsType[*net.OpError](err)
				require.True(t, isOpErr, "%v", err)
				assert.Equal(t, "dial", dialErr.Op)
				assert.Equal(t, "192.0.2.1:6379", dialErr.Addr.String())
			},
		},
		"a server that accepts and never answers": {
			cfg: redisclient.Config{Topology: redisclient.Topology{Addrs: []string{server}}},
			requires: func(t *testing.T, err error) {
				t.Helper()

				require.ErrorIs(t, err, os.ErrDeadlineExceeded)
				require.ErrorContains(t, err, server)
			},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rec := newTelemetryRecorder(t)
			dialers := through(t, silent)

			var (
				got   pools
				calls atomic.Int32
			)

			app := fx.New(
				fx.NopLogger,
				redisclient.Module,
				fx.Supply(dialers, fx.Annotate(rec.mp, fx.As(new(metric.MeterProvider)))),
				provide(redisclient.Spec{Config: tt.cfg, ConnectTimeout: 400 * time.Millisecond}, &calls),
				fx.Populate(&got),
			)

			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()

			err := app.Start(ctx)

			require.ErrorContains(t, err, `pinging client "orders"`)
			tt.requires(t, err)
			require.NoError(t, ctx.Err(), "it's known before the app's time to start is up")

			require.ErrorIs(t, got.Orders.Ping(t.Context()).Err(), redis.ErrClosed)
			require.Eventually(t, func() bool {
				_, found := rec.collect(t)["db.client.connections.usage"]

				return !found
			}, 5*time.Second, 10*time.Millisecond, "the pool metrics are unregistered")
		})
	}
}

func TestPingEndsBeforeTheStart(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		for _, tt := range []struct{ left, want time.Duration }{
			{left: 15 * time.Second, want: 14500 * time.Millisecond},
			{left: 5 * time.Second, want: 4500 * time.Millisecond},
			{left: time.Second, want: 900 * time.Millisecond},
			{left: 100 * time.Millisecond, want: 90 * time.Millisecond},
		} {
			start, cancelStart := context.WithTimeout(t.Context(), tt.left)
			ping, cancelPing := redisclient.PingContext(start)

			deadline, bounded := ping.Deadline()
			assert.True(t, bounded)
			assert.Equal(t, tt.want, time.Until(deadline), "with %s left", tt.left)

			cancelPing()
			cancelStart()
		}

		ping, cancel := redisclient.PingContext(t.Context())
		defer cancel()

		_, bounded := ping.Deadline()
		assert.False(t, bounded, "a start with no deadline gives the ping none")
	})
}
