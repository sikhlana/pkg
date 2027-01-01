package httpclient_test

import (
	"io/fs"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// configs holds each test client's Spec by name, supplied whole so constructors can pick their own.
type configs map[string]httpclient.Spec

// clients is what a test injects to reach the named clients, as an app would.
type clients struct {
	fx.In

	Billing *http.Client `name:"httpclient:client:billing" optional:"true"`
	Search  *http.Client `name:"httpclient:client:search"  optional:"true"`
}

// provide provides the client name from its entry in configs, counting its constructor's calls in calls.
func provide(name string, calls *atomic.Int32) fx.Option {
	return httpclient.ProvideClient(name, func(c configs) httpclient.Spec {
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

// missingCA returns a Spec with TLS enabled and a CA file that doesn't exist.
func missingCA(t *testing.T) httpclient.Spec {
	t.Helper()

	return httpclient.Spec{Config: httpclient.Config{TLS: tlsconfig.ClientConfig{
		Enabled: true,
		CA:      fileURI[[]byte](t.TempDir() + "/missing.pem"),
	}}}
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

func TestProvideClientGivesEachClientItsOwnSpec(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	got := inject(t, shared(slog.New(slog.DiscardHandler),
		configs{
			"billing": {Settings: httpclient.Settings{Timeout: time.Second}},
			"search":  {Settings: httpclient.Settings{Timeout: 5 * time.Second}},
		},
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
		httpclient.ProvideClient("billing", func() (httpclient.Spec, error) {
			return httpclient.Spec{}, fs.ErrPermission
		}),
		fx.Invoke(func(clients) {}),
	)

	require.ErrorIs(t, app.Err(), fs.ErrPermission)
}

func TestProvideClientRefusesAConstructorReturningAConfig(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(
		fx.NopLogger,
		httpclient.Module,
		httpclient.ProvideClient("billing", func() httpclient.Config {
			calls.Add(1)

			return httpclient.Config{}
		}),
	)

	require.ErrorIs(t, app.Err(), httpclient.ErrInvalidBuild)
	assert.Contains(t, app.Err().Error(), `"billing"`)
	assert.Zero(t, calls.Load())
}

func TestProvideClientChecksItsSettings(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(
		fx.NopLogger,
		shared(slog.New(slog.DiscardHandler),
			configs{"billing": {Settings: httpclient.Settings{DialTimeout: -time.Second}}},
			provide("billing", &calls),
		),
		fx.Invoke(func(clients) {}),
	)

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), `"billing"`)
	assert.Contains(t, app.Err().Error(), "Settings.DialTimeout")
}

func TestProvideClientDecorationReachesEveryClient(t *testing.T) {
	t.Parallel()

	var (
		calls  atomic.Int32
		mu     sync.Mutex
		builds []time.Duration
	)

	rec := newRecorder()
	billing, search := withProxy("http://proxy.test:3128"), withProxy("http://proxy.test:3128")
	billing.Timeout, search.Timeout = time.Second, 5*time.Second

	inject(t,
		shared(slog.New(rec), configs{"billing": billing, "search": search},
			provide("billing", &calls),
			provide("search", &calls),
		),
		fx.Decorate(func(p httpclient.Provider) httpclient.Provider {
			return func(spec httpclient.Spec, opts ...httpclient.Option) (*http.Client, error) {
				mu.Lock()

				builds = append(builds, spec.Timeout)
				mu.Unlock()

				return p(spec, opts...)
			}
		}),
	)

	var names []string

	for _, r := range rec.all() {
		if r.Message == "proxy url loaded" {
			names = append(names, r.Attrs["client"])
		}
	}

	assert.ElementsMatch(t, []time.Duration{time.Second, 5 * time.Second}, builds, "each build got its own spec")
	assert.ElementsMatch(t, []string{"billing", "search"}, names, "the decoration passed each client's name on")
}

func TestProvideClientLeavesAClientADecorationReusesAlone(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	tr := &trail{}
	srv := server(t, ok)
	reused := srv.Client()

	got := inject(t,
		shared(slog.New(slog.DiscardHandler), configs{"billing": {}, "search": {}},
			provide("billing", &calls),
			provide("search", &calls),
			httpclient.ProvideMiddleware("billing", func() step { return step{tr, "billing"} }),
			httpclient.ProvideMiddleware("search", func() step { return step{tr, "search"} }),
		),
		fx.Decorate(func(httpclient.Provider) httpclient.Provider {
			return func(httpclient.Spec, ...httpclient.Option) (*http.Client, error) { return reused, nil }
		}),
	)

	get(t, got.Billing, srv.URL)
	assert.Equal(t, []string{"billing"}, tr.all())

	get(t, got.Search, srv.URL)
	assert.Equal(t, []string{"billing", "search"}, tr.all())

	get(t, reused, srv.URL)
	assert.Equal(t, []string{"billing", "search"}, tr.all(), "the client itself gets no middleware")
}

func TestProvideClientForwardsAnnotations(t *testing.T) {
	t.Parallel()

	tr := &trail{}
	srv := server(t, ok)

	got := inject(t,
		httpclient.Module,
		fx.Supply(fx.Annotate(
			httpclient.Spec{Timeout: 3 * time.Second},
			fx.ResultTags(`name:"billing"`),
		)),
		fx.Supply(fx.Annotate("tagged", fx.ResultTags(`name:"label"`))),
		httpclient.ProvideClient("billing", func(s httpclient.Spec) httpclient.Spec {
			return s
		}, fx.ParamTags(`name:"billing"`)),
		httpclient.ProvideMiddleware("billing", func(label string) step {
			return step{tr, label}
		}, fx.ParamTags(`name:"label"`)),
	)

	get(t, got.Billing, srv.URL)

	assert.Equal(t, 3*time.Second, got.Billing.Timeout)
	assert.Equal(t, []string{"tagged"}, tr.all())
}

func TestProvideClientReloadIntervalIsPerClient(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	billingOld, billingNew := newProxy(t, "billing old"), newProxy(t, "billing new")
	searchOld, searchNew := newProxy(t, "search old"), newProxy(t, "search new")
	billingDir, searchDir := t.TempDir(), t.TempDir()

	billing := withProxyFile(writeProxyFile(t, billingDir, billingOld.url(nil)))
	billing.ReloadInterval = 10 * time.Millisecond

	search := withProxyFile(writeProxyFile(t, searchDir, searchOld.url(nil)))

	got := inject(t, shared(slog.New(slog.DiscardHandler), configs{"billing": billing, "search": search},
		provide("billing", &calls),
		provide("search", &calls),
	))

	writeProxyFile(t, billingDir, billingNew.url(nil))
	writeProxyFile(t, searchDir, searchNew.url(nil))
	time.Sleep(20 * time.Millisecond)

	_, body := get(t, got.Billing, "http://example.test/")
	assert.Equal(t, "via billing new", body)

	_, body = get(t, got.Search, "http://example.test/")
	assert.Equal(t, "via search old", body)
}
