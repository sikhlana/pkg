package httpopenapi_test

import (
	"net/http"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httpopenapi"
	"go.saifmahmud.name/pkg/http/httprouter"
)

func TestNewStandalone(t *testing.T) {
	t.Parallel()

	codecs := []httpnegotiation.Codec{httpnegotiation.JSON{}}
	doc := httpopenapi.New(httpopenapi.Params{Spec: httpopenapi.Spec{Title: "Sites"}, Codecs: codecs})

	sitesHandler := httprouter.RegisterFunc(func(g *echo.Group) {
		doc.On(g).GET("/sites/:id", ok, httpopenapi.Responds[site](http.StatusOK))
	})

	e, err := httprouter.NewProvider(
		httprouter.ProviderParams{Codecs: codecs},
	)(
		httprouter.Config{},
		[]httprouter.Handler{doc, sitesHandler},
	)
	require.NoError(t, err)

	got := load(t, e, httpopenapi.DefaultPath)

	assert.Equal(t, "Sites", got.Info.Title)
	assert.Equal(t, []string{"/sites/{id}"}, paths(got))
	assert.Equal(t, http.StatusOK, get(t, e, "/sites/a", nil).Code)
}

func TestNewSkipsNilCodecsAndSources(t *testing.T) {
	t.Parallel()

	var nilJSON *httpnegotiation.JSON

	e := router(
		t,
		httpopenapi.Params{
			Codecs:  []httpnegotiation.Codec{nil, nilJSON, httpnegotiation.JSON{}},
			Sources: []httpopenapi.SchemaSource{nil},
		},
		recording(func(g *httpopenapi.Group) {
			g.GET("/sites/:id", ok, httpopenapi.Responds[site](http.StatusOK))
		}),
	)

	op := operation(t, load(t, e, httpopenapi.DefaultPath), http.MethodGet, "/sites/{id}")

	assert.Contains(t, op.Responses.Status(http.StatusOK).Value.Content, "application/json")
}
