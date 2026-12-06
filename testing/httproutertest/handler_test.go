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
				func() httprouter.Config { return httprouter.Config{} },
				inspect,
			),
		)
	})

	assert.Contains(t, msg, `*httpserver.Server[name="httpserver:server:httproutertest"]`)
	assert.Contains(t, msg, "already provided")
}
