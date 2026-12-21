package httproutertest_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/testing/httproutertest"
)

func TestNewHandlerServesOneHandler(t *testing.T) {
	t.Parallel()

	env := httproutertest.NewHandler(t, newSites,
		httpserver.Module,
		httprouter.Module,
		httpnegotiation.Module,
		fx.Supply(fx.Annotate(fakeStore{"a.test"}, fx.As(new(store)))),
	)

	rec := env.Do(t, http.MethodGet, "/sites", nil)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))

	var sites []string

	env.Decode(t, rec, &sites)
	assert.Equal(t, []string{"a.test"}, sites)
}

func TestNewHandlerBuildsItsServerFromAZeroSpec(t *testing.T) {
	t.Parallel()

	var specs []httpserver.Spec

	httproutertest.NewHandler(t, inspect,
		httpserver.Module,
		httprouter.Module,
		httpnegotiation.Module,
		fx.Decorate(func(p httpserver.Provider) httpserver.Provider {
			return func(spec httpserver.Spec, opts ...httpserver.Option) (*httpserver.Server, error) {
				specs = append(specs, spec)

				return p(spec, opts...)
			}
		}),
	)

	require.Len(t, specs, 1)
	assert.Zero(t, specs[0].Config, "an empty config")
	assert.Zero(t, specs[0].Settings, "the default settings")
}

func TestNewHandlerFailsOnADuplicateServer(t *testing.T) {
	t.Parallel()

	msg := expectFailure(t, func(tb testing.TB) {
		httproutertest.NewHandler(
			tb,
			inspect,
			httpserver.Module,
			httprouter.Module,
			httprouter.ProvideServer(
				"httproutertest",
				func() httprouter.Spec { return httprouter.Spec{} },
				inspect,
			),
		)
	})

	assert.Contains(t, msg, `instance::wired:httproutertest"]`, "the name is wired twice")
	assert.Contains(t, msg, "already provided")
}
