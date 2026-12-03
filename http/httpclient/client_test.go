package httpclient_test

import (
	"io/fs"
	"log/slog"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/sikhlana/pkg/http/httpclient"
	"github.com/sikhlana/pkg/tls/tlsconfig"
)

// configs holds each test client's Config by name, supplied whole so constructors can pick their own.
type configs map[string]httpclient.Config

// clients is what a test injects to reach the named clients, as an app would.
type clients struct {
	fx.In

	Billing *http.Client `name:"httpclient:client:billing" optional:"true"`
	Search  *http.Client `name:"httpclient:client:search"  optional:"true"`
}

// provide provides the client name from its entry in configs, counting its constructor's calls in calls.
func provide(name string, calls *atomic.Int32) fx.Option {
	return httpclient.ProvideClient(name, func(c configs) httpclient.Config {
		calls.Add(1)

		return c[name]
	})
}

// shared returns the options every test app lists: the Module, a logger and the configs.
func shared(logger *slog.Logger, c configs, opts ...fx.Option) fx.Option {
	return fx.Options(append([]fx.Option{httpclient.Module, fx.Supply(logger, c)}, opts...)...)
}

// inject starts an app of opts that injects the clients, stops it at the end of the test, and returns the clients.
func inject(t *testing.T, opts ...fx.Option) clients {
	t.Helper()

	var got clients

	app := fxtest.New(t, append(opts, fx.Invoke(func(c clients) { got = c }))...)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	return got
}

// missingCA returns a Config with TLS enabled and a CA file that doesn't exist.
func missingCA(t *testing.T) httpclient.Config {
	t.Helper()

	return httpclient.Config{TLS: tlsconfig.ClientConfig{
		Enabled: true,
		CA:      fileURI[[]byte](t.TempDir() + "/missing.pem"),
	}}
}

func TestProvideClientBuildsNothingNotInjected(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fxtest.New(t, shared(slog.New(slog.DiscardHandler), configs{"billing": missingCA(t)},
		provide("billing", &calls),
		httpclient.ProvideMiddleware("billing", func() step {
			calls.Add(1)

			return step{&trail{}, "x"}
		}),
	))

	app.RequireStart().RequireStop()
	assert.Zero(t, calls.Load())
}

func TestProvideClientBuildFailureNamesTheClient(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(
		fx.NopLogger,
		shared(slog.New(slog.DiscardHandler), configs{"billing": missingCA(t)}, provide("billing", &calls)),
		fx.Invoke(func(clients) {}),
	)

	require.ErrorIs(t, app.Err(), fs.ErrNotExist)
	assert.Contains(t, app.Err().Error(), `"billing"`)
}

func TestProvideClientGivesEachClientItsOwnConfig(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	got := inject(t, shared(slog.New(slog.DiscardHandler),
		configs{"billing": {Timeout: time.Second}, "search": {Timeout: 5 * time.Second}},
		provide("billing", &calls),
		provide("search", &calls),
	))

	assert.Equal(t, time.Second, got.Billing.Timeout)
	assert.Equal(t, 5*time.Second, got.Search.Timeout)
}

func TestProvideClientTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(
		fx.NopLogger,
		shared(slog.New(slog.DiscardHandler), configs{}, provide("billing", &calls), provide("billing", &calls)),
	)

	require.Error(t, app.Err())
}

func TestProvideClientAcceptsAConstructorError(t *testing.T) {
	t.Parallel()

	app := fx.New(
		fx.NopLogger,
		httpclient.Module,
		httpclient.ProvideClient("billing", func() (httpclient.Config, error) {
			return httpclient.Config{}, fs.ErrPermission
		}),
		fx.Invoke(func(clients) {}),
	)

	require.ErrorIs(t, app.Err(), fs.ErrPermission)
}

func TestProvideClientDecorationReachesEveryClient(t *testing.T) {
	t.Parallel()

	var calls, builds atomic.Int32

	rec := newRecorder()
	proxyCfg := withProxy("http://proxy.test:3128")

	inject(t,
		shared(slog.New(rec), configs{"billing": proxyCfg, "search": proxyCfg},
			provide("billing", &calls),
			provide("search", &calls),
		),
		fx.Decorate(func(p httpclient.Provider) httpclient.Provider {
			return func(cfg httpclient.Config, opts ...httpclient.Option) (*http.Client, error) {
				builds.Add(1)

				return p(cfg, opts...)
			}
		}),
	)

	var names []string

	for _, r := range rec.all() {
		if r.Message == "proxy url loaded" {
			names = append(names, r.Attrs["client"])
		}
	}

	assert.Equal(t, int32(2), builds.Load())
	assert.ElementsMatch(t, []string{"billing", "search"}, names, "the decoration passed each client's name on")
}

func TestProvideClientForwardsAnnotations(t *testing.T) {
	t.Parallel()

	tr := &trail{}
	srv := server(t, ok)

	got := inject(t,
		httpclient.Module,
		fx.Supply(fx.Annotate(httpclient.Config{Timeout: 3 * time.Second}, fx.ResultTags(`name:"billing"`))),
		fx.Supply(fx.Annotate("tagged", fx.ResultTags(`name:"label"`))),
		httpclient.ProvideClient("billing", func(c httpclient.Config) httpclient.Config {
			return c
		}, fx.ParamTags(`name:"billing"`)),
		httpclient.ProvideMiddleware("billing", func(label string) step {
			return step{tr, label}
		}, fx.ParamTags(`name:"label"`)),
	)

	get(t, got.Billing, srv.URL)

	assert.Equal(t, 3*time.Second, got.Billing.Timeout)
	assert.Equal(t, []string{"tagged"}, tr.all())
}
