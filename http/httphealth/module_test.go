package httphealth_test

import (
	"bytes"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/sikhlana/pkg/config/configvalidator"
	"github.com/sikhlana/pkg/http/httphealth"
	"github.com/sikhlana/pkg/http/httpserver"
)

// database stands in for a client a check takes, counting how often it's built.
type database struct{}

// counted provides a *database counting its builds in built, and the check db, taking it and counting its
// constructor's calls in calls.
func counted(built, calls *atomic.Int32) fx.Option {
	return fx.Options(
		fx.Provide(func() *database {
			built.Add(1)

			return &database{}
		}),
		httphealth.ProvideCheck("db", func(*database) httphealth.CheckFunc {
			calls.Add(1)

			return passing
		}),
	)
}

func TestModuleBuildsNoCheckWhereNothingServesTheProbes(t *testing.T) {
	t.Parallel()

	var built, calls atomic.Int32

	err := run(t.Context(),
		httpserver.Module,
		httphealth.Module,
		fx.Supply(discard),
		counted(&built, &calls),
		idle,
	)

	require.NoError(t, err)
	assert.Zero(t, calls.Load(), "the check's constructor didn't run")
	assert.Zero(t, built.Load(), "the check's dependency wasn't built")
}

func TestModuleBuildsNoCheckWhereAServerRunsWithoutTheProbes(t *testing.T) {
	t.Parallel()

	var built, calls atomic.Int32

	_, cancel, result := background(t, false,
		httpserver.Module,
		httphealth.Module,
		fx.Supply(discard),
		counted(&built, &calls),
		provide("api"),
		httpserver.ProvideRunner("api"),
	)

	cancel()
	require.NoError(t, waitFor(t, result))
	assert.Zero(t, calls.Load(), "the check's constructor didn't run")
	assert.Zero(t, built.Load(), "the check's dependency wasn't built")
}

func TestModuleServerTakesItsSettingsFromConfig(t *testing.T) {
	t.Parallel()

	var lc net.ListenConfig

	free, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	port := free.Addr().(*net.TCPAddr).Port
	require.NoError(t, free.Close())

	var s *httpserver.Server

	app := fxtest.New(t,
		httphealth.Module,
		fx.Supply(httphealth.Config{Host: "127.0.0.1", Port: port}),
		fx.Invoke(fx.Annotate(func(hs *httpserver.Server) { s = hs }, fx.ParamTags(httphealth.BuiltServer))),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	require.NoError(t, s.Listen(t.Context()))
	t.Cleanup(func() { _ = s.Close() })

	assert.Equal(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), s.Addr().String())
}

func TestModuleConfigValidatesUnderItsKey(t *testing.T) {
	t.Parallel()

	type app struct {
		Health httphealth.Config `mapstructure:"health"`
	}

	err := configvalidator.Validate(&app{Health: httphealth.Config{Config: httpserver.Config{Port: 70000}}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "health.port")
}

func TestModuleInvalidConfigFailsStartupWhereTheServerRuns(t *testing.T) {
	t.Parallel()

	err := run(t.Context(),
		httphealth.Module,
		fx.Supply(httphealth.Config{Host: "127.0.0.1", Port: 70000}),
		httphealth.ProvideRunner(),
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "port")
}

func TestModuleAppWideDecorationsDontReachTheHealthServer(t *testing.T) {
	t.Parallel()

	var wrapped atomic.Int32

	s, cancel, result := background(t, true,
		httpserver.Module,
		httphealth.Module,
		fx.Supply(discard, healthConfig()),
		provide("api"),
		httpserver.ProvideRunner("api"),
		httphealth.ProvideRunner(),
		fx.Decorate(func(p httpserver.Provider) httpserver.Provider {
			return func(cfg httpserver.Config, h http.Handler, opts ...httpserver.Option) (*httpserver.Server, error) {
				return p(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					wrapped.Add(1)
					h.ServeHTTP(w, r)
				}), opts...)
			}
		}),
	)

	status, _, err := fetch(t.Context(), s.Health.Addr(), "/healthz")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, status)
	assert.Zero(t, wrapped.Load(), "the health server's request skipped the wrap")

	_, _, err = fetch(t.Context(), s.API.Addr(), "/")
	require.NoError(t, err)
	assert.Equal(t, int32(1), wrapped.Load(), "the decoration reaches the app's own server")

	cancel()
	require.NoError(t, waitFor(t, result))
}

// syncBuffer is a buffer safe for concurrent writes and reads.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

func TestModuleHealthServerRecordsCarryItsName(t *testing.T) {
	t.Parallel()

	var out syncBuffer

	_, cancel, result := background(t, true,
		httphealth.Module,
		fx.Supply(slog.New(slog.NewJSONHandler(&out, nil)), healthConfig()),
		httphealth.ProvideRunner(),
	)

	cancel()
	require.NoError(t, waitFor(t, result))
	assert.Contains(t, out.String(), `"msg":"http server listening","server":"httphealth"`)
}

func TestModuleMiddlewareCantTargetTheHealthServer(t *testing.T) {
	t.Parallel()

	app := fx.New(
		fx.NopLogger,
		httpserver.Module,
		httphealth.Module,
		fx.Supply(healthConfig()),
		httpserver.ProvideMiddleware(httphealth.DefaultRunnerName, func() httpserver.Middleware { return nil }),
		httphealth.ProvideRunner(),
	)

	require.ErrorIs(t, app.Err(), httpserver.ErrUnknownServer)
}

func TestModuleWorksWithoutALogger(t *testing.T) {
	t.Parallel()

	_, cancel, result := background(t, true, httphealth.Module, fx.Supply(healthConfig()), httphealth.ProvideRunner())

	cancel()
	require.NoError(t, waitFor(t, result))
}
