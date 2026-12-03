package httprestclient_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"time"

	"go.uber.org/fx"
	"resty.dev/v3"

	"github.com/sikhlana/pkg/http/httpclient"
	"github.com/sikhlana/pkg/http/httprestclient"
)

func ExampleNewProvider() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.URL.Path)
	}))
	defer srv.Close()

	cfg := httprestclient.Config{
		Timeout:    5 * time.Second,
		BaseURL:    srv.URL + "/v1",
		RetryCount: 2,
	}

	hc, err := httpclient.NewProvider(httpclient.ProviderParams{})(cfg.Config, httpclient.WithName("billing"))
	if err != nil {
		panic(err)
	}

	c, err := httprestclient.NewProvider(httprestclient.ProviderParams{})(cfg, hc)
	if err != nil {
		panic(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	res, err := c.R().SetContext(ctx).Get("invoices/7")
	if err != nil {
		panic(err)
	}

	fmt.Println(res.String())
	// Output: /v1/invoices/7
}

// billingConfig is a billing module's operator settings, the REST client's among them.
type billingConfig struct {
	Client httprestclient.Config `mapstructure:"client"`
}

func ExampleProvideClient() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.Header.Get("X-Tenant"))
	}))
	defer srv.Close()

	app := fx.New(
		fx.NopLogger,
		fx.Supply(billingConfig{Client: httprestclient.Config{BaseURL: srv.URL}}),
		httpclient.Module,
		httprestclient.Module,
		httprestclient.ProvideClient("billing", func(c billingConfig) httprestclient.Config {
			return c.Client
		}),
		fx.Decorate(fx.Annotate(
			func(c *resty.Client) *resty.Client {
				return c.AddRequestMiddleware(func(_ *resty.Client, r *resty.Request) error {
					r.SetHeader("X-Tenant", "acme")

					return nil
				})
			},
			fx.ParamTags(httprestclient.NameTag("billing")),
			fx.ResultTags(httprestclient.NameTag("billing")),
		)),
		fx.Invoke(fx.Annotate(func(c *resty.Client) error {
			res, err := c.R().SetContext(context.Background()).Get("/")
			if err != nil {
				return err
			}

			fmt.Println(res.String())

			return nil
		}, fx.ParamTags(httprestclient.NameTag("billing")))),
	)

	if err := app.Err(); err != nil {
		panic(err)
	}

	// Output: acme
}
