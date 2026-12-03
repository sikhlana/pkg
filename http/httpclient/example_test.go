package httpclient_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/fx"

	"github.com/sikhlana/pkg/http/httpclient"
)

// userAgent sets the User-Agent of every request it passes on.
type userAgent string

func (ua userAgent) RoundTrip(r *http.Request, next http.RoundTripper) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("User-Agent", string(ua))

	return next.RoundTrip(r)
}

func ExampleNewProvider() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.UserAgent())
	}))
	defer srv.Close()

	p := httpclient.NewProvider(httpclient.ProviderParams{Logger: slog.New(slog.DiscardHandler)})

	c, err := p(httpclient.Config{Timeout: 5 * time.Second}, httpclient.WithName("billing"))
	if err != nil {
		panic(err)
	}

	c.Transport = httpclient.Chain(c.Transport, userAgent("billing/1.0"))

	resp, err := c.Get(srv.URL)
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()

	fmt.Println(resp.Status)
	// Output: 200 OK
}

// billingConfig is a billing module's operator settings, the client's among them.
type billingConfig struct {
	Client httpclient.Config `mapstructure:"client"`
}

func ExampleProvideMiddleware() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.Method)
	}))
	defer srv.Close()

	app := fx.New(
		fx.NopLogger,
		fx.Supply(billingConfig{Client: httpclient.Config{Timeout: 5 * time.Second}}),
		fx.Supply(fx.Annotate(noop.NewTracerProvider(), fx.As(new(trace.TracerProvider)))),
		httpclient.Module,
		httpclient.ProvideClient("billing", func(c billingConfig) httpclient.Config {
			return c.Client
		}),
		httpclient.ProvideMiddleware("billing", func(tp trace.TracerProvider) httpclient.Middleware {
			return httpclient.Ordered(-900, httpclient.Decorator(func(next http.RoundTripper) http.RoundTripper {
				return otelhttp.NewTransport(next, otelhttp.WithTracerProvider(tp))
			}))
		}),
		fx.Invoke(fx.Annotate(func(c *http.Client) error {
			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
			if err != nil {
				return err
			}

			resp, err := c.Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()

			fmt.Println(resp.Status)

			return nil
		}, fx.ParamTags(httpclient.NameTag("billing")))),
	)

	if err := app.Err(); err != nil {
		panic(err)
	}

	// Output: 200 OK
}
