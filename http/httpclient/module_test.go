package httpclient_test

import (
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpclient"
)

func TestModuleWorksWithoutALogger(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	got := inject(t, httpclient.Module, fx.Supply(configs{"billing": {}}), provide("billing", &calls))

	require.NotNil(t, got.Billing)
}

func TestModuleFailsOnAnUnknownMiddlewareTarget(t *testing.T) {
	t.Parallel()

	var clientCalls, mwCalls atomic.Int32

	app := fx.New(
		fx.NopLogger,
		shared(slog.New(slog.DiscardHandler), configs{"billing": {}},
			provide("billing", &clientCalls),
			httpclient.ProvideMiddleware("biling", func() step {
				mwCalls.Add(1)

				return step{&trail{}, "x"}
			}),
		),
	)

	require.ErrorIs(t, app.Err(), httpclient.ErrUnknownClient)
	assert.Contains(t, app.Err().Error(), `"biling"`)
	assert.Zero(t, clientCalls.Load())
	assert.Zero(t, mwCalls.Load())
}

func TestModuleFailsOnAnInvalidName(t *testing.T) {
	t.Parallel()

	helpers := map[string]func(name string) fx.Option{
		"ProvideClient": func(name string) fx.Option {
			return httpclient.ProvideClient(name, func() httpclient.Spec { return httpclient.Spec{} })
		},
		"ProvideMiddleware": func(name string) fx.Option {
			return httpclient.ProvideMiddleware(name, func() httpclient.Middleware { return nil })
		},
	}

	for helper, option := range helpers {
		for _, name := range []string{"", "billing:v2", `a"b`, "a b", "café", "Billing", "billing.v2"} {
			t.Run(helper+"/"+name, func(t *testing.T) {
				t.Parallel()

				app := fx.New(fx.NopLogger, shared(slog.New(slog.DiscardHandler), configs{}, option(name)))

				require.ErrorIs(t, app.Err(), httpclient.ErrInvalidName)
				assert.Contains(t, app.Err().Error(), fmt.Sprintf("%q", name))
			})
		}
	}
}

func TestModuleAcceptsValidNames(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	inject(t, shared(slog.New(slog.DiscardHandler), configs{"billing_v2-internal-1": {}},
		provide("billing_v2-internal-1", &calls),
		httpclient.ProvideMiddleware("billing_v2-internal-1", func() httpclient.Middleware { return nil }),
		fx.Invoke(fx.Annotate(func(*http.Client) {}, fx.ParamTags(httpclient.NameTag("billing_v2-internal-1")))),
	))

	assert.Equal(t, int32(1), calls.Load())
}

func TestProvideMiddlewareRunsInOrder(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	tr := &trail{}
	srv := server(t, ok)

	got := inject(t, shared(slog.New(slog.DiscardHandler), configs{"billing": {}},
		provide("billing", &calls),
		httpclient.ProvideMiddleware("billing", func() orderedStep { return orderedStep{step{tr, "200"}, 200} }),
		httpclient.ProvideMiddleware("billing", func() orderedStep { return orderedStep{step{tr, "10"}, 10} }),
		httpclient.ProvideMiddleware("billing", func() orderedStep { return orderedStep{step{tr, "100"}, 100} }),
		httpclient.ProvideMiddleware("billing", func() httpclient.Middleware {
			return httpclient.Ordered(1, orderedStep{step{tr, "declared 100, wired 1"}, 100})
		}),
	))

	get(t, got.Billing, srv.URL)

	assert.Equal(t, []string{"declared 100, wired 1", "10", "100", "200"}, tr.all())
}

func TestProvideMiddlewareStaysWithItsClient(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	tr := &trail{}
	srv := server(t, ok)

	got := inject(t, shared(slog.New(slog.DiscardHandler), configs{"billing": {}, "search": {}},
		provide("billing", &calls),
		provide("search", &calls),
		httpclient.ProvideMiddleware("search", func() step { return step{tr, "search"} }),
	))

	get(t, got.Billing, srv.URL)
	assert.Empty(t, tr.all())

	get(t, got.Search, srv.URL)
	assert.Equal(t, []string{"search"}, tr.all())
}

func TestProvideMiddlewareLeavesOutANilMiddleware(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	tr := &trail{}
	srv := server(t, ok)

	got := inject(t, shared(slog.New(slog.DiscardHandler), configs{"billing": {}},
		provide("billing", &calls),
		httpclient.ProvideMiddleware("billing", func() httpclient.Middleware { return nil }),
		httpclient.ProvideMiddleware("billing", func() step { return step{tr, "returned"} }),
	))

	status, body := get(t, got.Billing, srv.URL)

	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "ok", body)
	assert.Equal(t, []string{"returned"}, tr.all())
}

func TestProvideMiddlewareCallsADecoratorOnce(t *testing.T) {
	t.Parallel()

	var calls, decorations, requests atomic.Int32

	srv := server(t, ok)

	got := inject(t, shared(slog.New(slog.DiscardHandler), configs{"billing": {}},
		provide("billing", &calls),
		httpclient.ProvideMiddleware("billing", func() httpclient.Middleware {
			return httpclient.Ordered(5, countingDecorator(&decorations, &requests))
		}),
	))

	for range 100 {
		get(t, got.Billing, srv.URL)
	}

	assert.Equal(t, int32(1), decorations.Load())
	assert.Equal(t, int32(100), requests.Load())
}

func TestProvideMiddlewareRunsOnEveryRedirectHop(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	tr := &trail{}
	mux := http.NewServeMux()
	mux.Handle("/old", http.RedirectHandler("/new", http.StatusFound))
	mux.Handle("/new", ok)
	srv := server(t, mux)

	got := inject(t, shared(slog.New(slog.DiscardHandler), configs{"billing": {}},
		provide("billing", &calls),
		httpclient.ProvideMiddleware("billing", func() httpclient.Middleware {
			return httpclient.MiddlewareFunc(func(r *http.Request, next http.RoundTripper) (*http.Response, error) {
				tr.add(r.URL.Path)

				return next.RoundTrip(r)
			})
		}),
	))

	_, body := get(t, got.Billing, srv.URL+"/old")

	assert.Equal(t, "ok", body)
	assert.Equal(t, []string{"/old", "/new"}, tr.all())
}
