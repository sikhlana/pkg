package httpserver_test

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/kernelrun"
)

func TestEachCommandRunsWhatItOptsIn(t *testing.T) {
	t.Parallel()

	var apiCalls, adminCalls, mwCalls atomic.Int32

	command := func(opts ...fx.Option) error {
		return run(t, shared(slog.New(slog.DiscardHandler), configs{"api": plain(), "admin": plain()},
			provide("api", &apiCalls),
			provide("admin", &adminCalls),
			httpserver.ProvideMiddleware("api", func() httpserver.Middleware {
				mwCalls.Add(1)

				return step{&trail{}, "api"}
			}),
		), fx.Options(opts...))
	}

	require.NoError(t, command(idle), "migrate")
	assert.Zero(t, apiCalls.Load(), "migrate builds no server")
	assert.Zero(t, adminCalls.Load(), "migrate builds no server")
	assert.Zero(t, mwCalls.Load(), "migrate builds no middleware")

	var answers []string

	require.NoError(t, command(
		httpserver.ProvideRunner("api"),
		httpserver.ProvideRunner("admin"),
		probe(func(ctx context.Context, s servers) error {
			_, api, err := fetch(ctx, s.API.Addr())
			if err != nil {
				return err
			}

			_, admin, err := fetch(ctx, s.Admin.Addr())
			answers = []string{api, admin}

			return err
		}),
	), "serve")
	assert.Equal(t, []string{"api", "admin"}, answers)
	assert.Equal(t, int32(1), apiCalls.Load())
	assert.Equal(t, int32(1), adminCalls.Load())
	assert.Equal(t, int32(1), mwCalls.Load())
}

func TestBindFailureFailsStartup(t *testing.T) {
	t.Parallel()

	var lc net.ListenConfig

	taken, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	t.Cleanup(func() { _ = taken.Close() })

	var (
		calls atomic.Int32
		ran   atomic.Bool
	)

	cfg := hostPort(t, taken.Addr())
	cfg.ShutdownTimeout = time.Second

	err = run(t,
		shared(slog.New(slog.DiscardHandler), configs{"api": cfg}, provide("api", &calls)),
		httpserver.ProvideRunner("api"),
		probe(func(context.Context, servers) error {
			ran.Store(true)

			return nil
		}),
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), `"api"`)
	assert.Contains(t, err.Error(), taken.Addr().String())
	assert.False(t, ran.Load(), "no runner runs")
}

func TestFailedStartReleasesTheSocket(t *testing.T) {
	t.Parallel()

	var (
		calls atomic.Int32
		addr  string
	)

	errLater := errors.New("a later start step failed")

	// Injecting the runners makes this hook append after the server's.
	type afterRunners struct {
		fx.In

		Lifecycle fx.Lifecycle
		Runners   []kernelrun.Runner `group:"kernelrun:runner"`
		Servers   servers
	}

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"api": plain()}, provide("api", &calls)),
		httpserver.ProvideRunner("api"),
		fx.Invoke(func(p afterRunners) {
			p.Lifecycle.Append(fx.StartHook(func() error {
				addr = p.Servers.API.Addr().String()

				return errLater
			}))
		}),
	)

	require.ErrorIs(t, err, errLater)
	require.NotEmpty(t, addr, "the server bound before the failing hook")

	var lc net.ListenConfig

	l, err := lc.Listen(t.Context(), "tcp", addr)
	require.NoError(t, err, "the socket was released")
	require.NoError(t, l.Close())
}

func TestOneServerFailingStopsTheOther(t *testing.T) {
	t.Parallel()

	var apiCalls, adminCalls atomic.Int32

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"api": plain(), "admin": plain()},
			provide("api", &apiCalls),
			provide("admin", &adminCalls),
		),
		httpserver.ProvideRunner("api"),
		httpserver.ProvideRunner("admin"),
		probe(func(ctx context.Context, s servers) error {
			if err := httpserver.BreakListener(s.Admin); err != nil {
				return err
			}

			<-ctx.Done()

			return nil
		}),
	)

	require.ErrorIs(t, err, net.ErrClosed)
	assert.Contains(t, err.Error(), "httpserver:admin")
	assert.NotContains(t, err.Error(), "httpserver:api", "api drained cleanly")
}

func TestUnknownRunnerFailsStartup(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"api": plain()}, provide("api", &calls)),
		httpserver.ProvideRunner("apii"),
	)

	require.ErrorIs(t, err, httpserver.ErrUnknownServer)
	assert.Contains(t, err.Error(), `"apii"`)
	assert.Zero(t, calls.Load())
}

// store is a dependency an app forgets to provide.
type store struct{}

func TestRunnerReportsWhatItsServerIsMissing(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	needsStore := httpserver.ProvideServer("api", func(*store) httpserver.Spec { return httpserver.Spec{} })

	cases := map[string]struct {
		missing string
		opts    fx.Option
	}{
		"the server's input": {
			missing: "*httpserver_test.store",
			opts:    fx.Options(httpserver.Module, needsStore),
		},
		"a middleware's input": {
			missing: "*httpserver_test.store",
			opts: fx.Options(httpserver.Module, provide("api", &calls),
				httpserver.ProvideMiddleware("api", func(*store) httpserver.Middleware { return nil })),
		},
		"the Module": {
			missing: "httpserver.Provider",
			opts:    provide("api", &calls),
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := run(t, tc.opts, fx.Supply(configs{"api": plain()}), httpserver.ProvideRunner("api"), idle)

			require.ErrorContains(t, err, "missing type: "+tc.missing)
			assert.NotErrorIs(t, err, httpserver.ErrUnknownServer, "the server is provided")
		})
	}
}

func TestRunnerServesAServerProvidedWithoutProvideServer(t *testing.T) {
	t.Parallel()

	var answer string

	err := run(t,
		httpserver.Module,
		fx.Provide(fx.Annotate(func(p httpserver.Provider) (*httpserver.Server, error) {
			return p(httpserver.Spec{Config: plain(), Handler: ok})
		}, fx.ResultTags(httpserver.NameTag("api")))),
		httpserver.ProvideRunner("api"),
		probe(func(ctx context.Context, s servers) error {
			var err error

			_, answer, err = fetch(ctx, s.API.Addr())

			return err
		}),
	)

	require.NoError(t, err)
	assert.Equal(t, "ok", answer)
}

// running injects the group the servers a command runs join, by its literal tag, as a watching module would.
type running struct {
	fx.In

	Servers []httpserver.Running `group:"httpserver:running"`
}

func TestRunningGroupTag(t *testing.T) {
	t.Parallel()

	assert.Equal(t, `group:"httpserver:running"`, httpserver.RunningGroup)
}

func TestRunningListsOnlyTheServersACommandRuns(t *testing.T) {
	t.Parallel()

	var (
		apiCalls, adminCalls atomic.Int32
		got                  []httpserver.Running
		api                  *httpserver.Server
	)

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"api": plain(), "admin": plain()},
			provide("api", &apiCalls),
			provide("admin", &adminCalls),
		),
		httpserver.ProvideRunner("api"),
		fx.Invoke(func(r running, s servers) {
			got = r.Servers
			api = s.API
		}),
		probe(func(context.Context, servers) error { return nil }),
	)

	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "api", got[0].Name)
	assert.Same(t, api, got[0].Server)
}

func TestRunningIsEmptyWhenACommandRunsNoServers(t *testing.T) {
	t.Parallel()

	var (
		calls atomic.Int32
		got   []httpserver.Running
	)

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"api": plain()}, provide("api", &calls)),
		fx.Invoke(func(r running) { got = r.Servers }),
		idle,
	)

	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Zero(t, calls.Load(), "no server is built")
}

func TestRunningListsAServerProvidedInsideAnotherModule(t *testing.T) {
	t.Parallel()

	var (
		calls atomic.Int32
		got   []httpserver.Running
	)

	// A layer over httpserver, such as httprouter, provides its servers from inside its own module.
	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"web": plain()},
			fx.Module("httprouter", provide("web", &calls)),
		),
		httpserver.ProvideRunner("web"),
		fx.Invoke(func(r running) { got = r.Servers }),
		probe(func(context.Context, servers) error { return nil }),
	)

	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "web", got[0].Name)
	assert.NotNil(t, got[0].Server)
}

func TestRunningAnUnknownServerFailsStartup(t *testing.T) {
	t.Parallel()

	watcher := fx.Module("watcher", fx.Invoke(func(running) {}))

	// fx builds what a module's fx.Invoke takes in the order the modules are listed, so a watching module can read the
	// group before Module checks anything.
	for name, order := range map[string]func(module, watcher fx.Option) fx.Option{
		"watched after Module":  func(module, watcher fx.Option) fx.Option { return fx.Options(module, watcher) },
		"watched before Module": func(module, watcher fx.Option) fx.Option { return fx.Options(watcher, module) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var calls atomic.Int32

			module := shared(slog.New(slog.DiscardHandler), configs{"api": plain()}, provide("api", &calls))
			err := run(t, order(module, watcher), httpserver.ProvideRunner("apii"))

			require.ErrorIs(t, err, httpserver.ErrUnknownServer)
			assert.Contains(t, err.Error(), `"apii"`)
		})
	}
}
