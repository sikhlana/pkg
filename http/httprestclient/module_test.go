package httprestclient_test

import (
	"fmt"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"resty.dev/v3"

	"github.com/sikhlana/pkg/http/httprestclient"
)

func TestModuleFailsOnAnInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "billing:v2", `a"b`, "a b", "café"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := fx.New(fx.NopLogger, shared(configs{},
				httprestclient.ProvideClient(name, func() httprestclient.Config { return httprestclient.Config{} }),
			))

			require.ErrorIs(t, app.Err(), httprestclient.ErrInvalidName)
			assert.Contains(t, app.Err().Error(), fmt.Sprintf("%q", name))
		})
	}
}

func TestModuleDecorationReachesEveryClient(t *testing.T) {
	t.Parallel()

	var (
		mu    sync.Mutex
		bases []string
		calls atomic.Int32
	)

	got := inject(t,
		shared(configs{
			"billing": {BaseURL: "https://billing.test"},
			"search":  {BaseURL: "https://search.test"},
		},
			provide("billing", &calls),
			provide("search", &calls),
		),
		fx.Decorate(func(p httprestclient.Provider) httprestclient.Provider {
			return func(cfg httprestclient.Config, hc *http.Client) (*resty.Client, error) {
				mu.Lock()

				bases = append(bases, cfg.BaseURL)
				mu.Unlock()

				return p(cfg, hc)
			}
		}),
	)

	require.NotNil(t, got.Billing)
	require.NotNil(t, got.Search)

	mu.Lock()
	defer mu.Unlock()

	assert.Equal(t, []string{"https://billing.test", "https://search.test"}, slices.Sorted(slices.Values(bases)))
}
