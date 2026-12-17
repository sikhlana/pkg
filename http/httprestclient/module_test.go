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

	"go.saifmahmud.name/pkg/http/httprestclient"
)

func TestModuleFailsOnAnInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "billing:v2", `a"b`, "a b", "café", "Billing", "billing.v2"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := fx.New(fx.NopLogger, shared(specs{},
				httprestclient.ProvideClient(name, func() httprestclient.Spec { return httprestclient.Spec{} }),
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
		shared(specs{
			"billing": base("https://billing.test"),
			"search":  base("https://search.test"),
		},
			provide("billing", &calls),
			provide("search", &calls),
		),
		fx.Decorate(func(p httprestclient.Provider) httprestclient.Provider {
			return func(spec httprestclient.Spec, hc *http.Client) (*resty.Client, error) {
				mu.Lock()

				bases = append(bases, spec.Config.BaseURL)
				mu.Unlock()

				return p(spec, hc)
			}
		}),
	)

	require.NotNil(t, got.Billing)
	require.NotNil(t, got.Search)

	mu.Lock()
	defer mu.Unlock()

	assert.Equal(t, []string{"https://billing.test", "https://search.test"}, slices.Sorted(slices.Values(bases)))
}
