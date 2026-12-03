package httprestclient_test

import (
	"io/fs"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"resty.dev/v3"

	"github.com/sikhlana/pkg/http/httpclient"
	"github.com/sikhlana/pkg/http/httprestclient"
	"github.com/sikhlana/pkg/tls/tlsconfig"
)

// configs holds each test client's Config by name, supplied whole so constructors can pick their own.
type configs map[string]httprestclient.Config

// clients is what a test injects to reach the named clients of both layers, as an app would.
type clients struct {
	fx.In

	Billing     *resty.Client `name:"httprestclient:client:billing" optional:"true"`
	Search      *resty.Client `name:"httprestclient:client:search"  optional:"true"`
	BillingHTTP *http.Client  `name:"httpclient:client:billing"     optional:"true"`
}

// provide provides the REST client name from its entry in configs, counting its constructor's calls in calls.
func provide(name string, calls *atomic.Int32) fx.Option {
	return httprestclient.ProvideClient(name, func(c configs) httprestclient.Config {
		calls.Add(1)

		return c[name]
	})
}

// shared returns the options every test app lists: both Modules and the configs.
func shared(c configs, opts ...fx.Option) fx.Option {
	return fx.Options(append([]fx.Option{httpclient.Module, httprestclient.Module, fx.Supply(c)}, opts...)...)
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

// missingCA returns a Config for baseURL with TLS enabled and a CA file that doesn't exist.
func missingCA(t *testing.T) httprestclient.Config {
	t.Helper()

	return httprestclient.Config{
		TLS: tlsconfig.ClientConfig{
			Enabled: true,
			CA:      fileURI[[]byte](t.TempDir() + "/missing.pem"),
		},
		BaseURL: "https://api.test",
	}
}

func TestProvideClientSitsOnTheHTTPClientOfTheSameName(t *testing.T) {
	t.Parallel()

	var calls, sent atomic.Int32

	b := newBackend(t, http.StatusOK)
	cfg := fast(b.srv.URL, 0)
	cfg.Timeout = 3 * time.Second

	got := inject(t, shared(configs{"billing": cfg},
		provide("billing", &calls),
		httpclient.ProvideMiddleware("billing", func() httpclient.Middleware {
			return httpclient.MiddlewareFunc(func(r *http.Request, next http.RoundTripper) (*http.Response, error) {
				sent.Add(1)

				return next.RoundTrip(r)
			})
		}),
	))

	res, err := got.Billing.R().SetContext(t.Context()).Get("users/7")
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, res.StatusCode())
	assert.Same(t, got.BillingHTTP, got.Billing.Client())
	assert.Equal(t, 3*time.Second, got.BillingHTTP.Timeout)
	assert.Equal(t, int32(1), sent.Load(), "the request went through the httpclient client's chain")
	assert.Equal(t, int32(1), calls.Load(), "both layers built from one config call")
}

func TestProvideClientBuildsNothingNotInjected(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fxtest.New(t, shared(configs{"billing": missingCA(t)}, provide("billing", &calls)))

	app.RequireStart().RequireStop()
	assert.Zero(t, calls.Load())
}

func TestProvideClientBuildFailureNamesTheClient(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(
		fx.NopLogger,
		shared(configs{"billing": missingCA(t)}, provide("billing", &calls)),
		fx.Invoke(fx.Annotate(func(*resty.Client) {}, fx.ParamTags(httprestclient.NameTag("billing")))),
	)

	require.ErrorIs(t, app.Err(), fs.ErrNotExist)
	assert.Contains(t, app.Err().Error(), `"billing"`)
}

func TestProvideClientRESTBuildFailureNamesTheClient(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(
		fx.NopLogger,
		shared(configs{"billing": {}}, provide("billing", &calls)),
		fx.Invoke(fx.Annotate(func(*resty.Client) {}, fx.ParamTags(httprestclient.NameTag("billing")))),
	)

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), `rest client "billing"`)
	assert.Contains(t, app.Err().Error(), "base_url")
}

func TestProvideClientReportsEveryConfigProblemAtOnce(t *testing.T) {
	t.Parallel()

	invokes := map[string]fx.Option{
		"rest client": fx.Invoke(fx.Annotate(func(*resty.Client) {}, fx.ParamTags(httprestclient.NameTag("billing")))),
		"http client": fx.Invoke(fx.Annotate(func(*http.Client) {}, fx.ParamTags(httpclient.NameTag("billing")))),
	}

	for injected, invoke := range invokes {
		t.Run(injected, func(t *testing.T) {
			t.Parallel()

			var calls atomic.Int32

			app := fx.New(
				fx.NopLogger,
				shared(
					configs{"billing": {Config: httpclient.Config{Timeout: -time.Second}}},
					provide("billing", &calls),
				),
				invoke,
			)

			require.Error(t, app.Err())
			assert.Contains(t, app.Err().Error(), `"billing"`)
			assert.Contains(t, app.Err().Error(), "timeout")
			assert.Contains(t, app.Err().Error(), "base_url")
		})
	}
}

func TestProvideClientMiddlewareRunsOnEveryAttempt(t *testing.T) {
	t.Parallel()

	var calls, attempts atomic.Int32

	b := newBackend(t, http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusOK)

	got := inject(t, shared(configs{"billing": fast(b.srv.URL, 2)},
		provide("billing", &calls),
		httpclient.ProvideMiddleware("billing", func() httpclient.Middleware {
			return httpclient.MiddlewareFunc(func(r *http.Request, next http.RoundTripper) (*http.Response, error) {
				attempts.Add(1)

				return next.RoundTrip(r)
			})
		}),
	))

	res, err := got.Billing.R().SetContext(t.Context()).Get("/")
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, res.StatusCode())
	assert.Equal(t, int32(3), attempts.Load())
}

func TestProvideClientTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(fx.NopLogger, shared(configs{}, provide("billing", &calls), provide("billing", &calls)))

	require.Error(t, app.Err())
}

func TestProvideClientAcceptsAConstructorError(t *testing.T) {
	t.Parallel()

	app := fx.New(
		fx.NopLogger,
		shared(configs{}),
		httprestclient.ProvideClient("billing", func() (httprestclient.Config, error) {
			return httprestclient.Config{}, fs.ErrPermission
		}),
		fx.Invoke(func(clients) {}),
	)

	require.ErrorIs(t, app.Err(), fs.ErrPermission)
}

func TestProvideClientForwardsAnnotations(t *testing.T) {
	t.Parallel()

	got := inject(t,
		shared(configs{}),
		fx.Supply(fx.Annotate(httprestclient.Config{BaseURL: "https://api.test"}, fx.ResultTags(`name:"billing"`))),
		httprestclient.ProvideClient("billing", func(c httprestclient.Config) httprestclient.Config {
			return c
		}, fx.ParamTags(`name:"billing"`)),
	)

	assert.Equal(t, "https://api.test", got.Billing.BaseURL())
}
