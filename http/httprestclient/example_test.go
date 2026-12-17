package httprestclient_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"time"

	"go.uber.org/fx"
	"resty.dev/v3"

	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httprestclient"
)

func ExampleNewProvider() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.URL.Path)
	}))
	defer srv.Close()

	spec := httprestclient.Spec{
		Config: httprestclient.Config{BaseURL: srv.URL + "/v1"},
		Settings: httprestclient.Settings{
			Settings:   httpclient.Settings{Timeout: 5 * time.Second},
			RetryCount: 2,
		},
	}

	hc, err := httpclient.NewProvider(httpclient.ProviderParams{})(
		httpclient.Spec{Config: spec.Config.Config, Settings: spec.Settings.Settings},
		httpclient.WithName("billing"),
	)
	if err != nil {
		panic(err)
	}

	c, err := httprestclient.NewProvider(httprestclient.ProviderParams{})(spec, hc)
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
		httprestclient.ProvideClient("billing", func(c billingConfig) httprestclient.Spec {
			return httprestclient.Spec{Config: c.Client, RetryCount: 2}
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
