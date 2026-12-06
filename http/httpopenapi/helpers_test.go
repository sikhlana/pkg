package httpopenapi_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httpopenapi"
	"go.saifmahmud.name/pkg/http/httprouter"
)

// handler builds a router's handler from the server's Document.
type handler func(d *httpopenapi.Document) httprouter.Handler

// recording returns a handler that registers its routes through a recording group over its own, made with opts.
func recording(register func(g *httpopenapi.Group), opts ...httpopenapi.GroupOption) handler {
	return func(d *httpopenapi.Document) httprouter.Handler {
		return httprouter.RegisterFunc(func(g *echo.Group) {
			register(d.On(g, opts...))
		})
	}
}

// plain returns a handler that registers its routes on its own group, without recording them.
func plain(register func(g *echo.Group)) handler {
	return func(*httpopenapi.Document) httprouter.Handler {
		return httprouter.RegisterFunc(register)
	}
}

// coreCodecs returns the codecs httpnegotiation.Module plugs in.
func coreCodecs() []httpnegotiation.Codec {
	return []httpnegotiation.Codec{httpnegotiation.JSON{}, httpnegotiation.Text{}}
}

// standalone builds a router by hand, as the README's Standalone section does: a Document from p, with the core
// codecs when p has none, passed to the Provider beside the handlers built from it.
func standalone(p httpopenapi.Params, handlers ...handler) (*echo.Echo, *httpopenapi.Document, error) {
	if p.Codecs == nil {
		p.Codecs = coreCodecs()
	}

	if p.Spec.Title == "" {
		p.Spec.Title = "api"
	}

	d := httpopenapi.New(p)
	hs := []httprouter.Handler{d}

	for _, h := range handlers {
		hs = append(hs, h(d))
	}

	e, err := httprouter.NewProvider(httprouter.ProviderParams{Codecs: p.Codecs})(httprouter.Config{}, hs)

	return e, d, err
}

// router builds a router as standalone does, failing the test on an error.
func router(t *testing.T, p httpopenapi.Params, handlers ...handler) *echo.Echo {
	t.Helper()

	e, _, err := standalone(p, handlers...)
	require.NoError(t, err)

	return e
}

// get serves a GET for target on h and returns the recorded response.
func get(t *testing.T, h http.Handler, target string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)

	maps.Copy(req.Header, header)

	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	return w
}

// raw fetches the document at /openapi.json from h and returns it decoded into plain values.
func raw(t *testing.T, h http.Handler) map[string]any {
	t.Helper()

	w := get(t, h, httpopenapi.DefaultPath, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var doc map[string]any

	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &doc))

	return doc
}

// load fetches the document at path from h, loads it with its references resolved, and requires it to be a valid
// OpenAPI 3.1 document.
func load(t *testing.T, h http.Handler, path string) *openapi3.T {
	t.Helper()

	w := get(t, h, path, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	doc, err := openapi3.NewLoader().LoadFromData(w.Body.Bytes())
	require.NoError(t, err)
	require.NoError(t, doc.Validate(t.Context()), w.Body.String())

	return doc
}

// document builds a router from handlers with the core codecs, and loads its document.
func document(t *testing.T, handlers ...handler) *openapi3.T {
	t.Helper()

	return load(t, router(t, httpopenapi.Params{}, handlers...), httpopenapi.DefaultPath)
}

// operation returns the operation for method at path in doc, requiring it.
func operation(t *testing.T, doc *openapi3.T, method, path string) *openapi3.Operation {
	t.Helper()

	item := doc.Paths.Value(path)
	require.NotNil(t, item, "no path %s", path)

	op := item.GetOperation(method)
	require.NotNil(t, op, "no %s %s", method, path)

	return op
}

// component returns the schema of component name in doc, requiring it.
func component(t *testing.T, doc *openapi3.T, name string) *openapi3.Schema {
	t.Helper()

	ref := doc.Components.Schemas[name]
	require.NotNil(t, ref, "no component %s", name)

	return ref.Value
}

// at walks doc's plain values by keys, requiring each step.
func at(t *testing.T, doc any, keys ...string) any {
	t.Helper()

	cur := doc

	for _, k := range keys {
		m, ok := cur.(map[string]any)
		require.True(t, ok, "%v isn't an object at %q", cur, k)

		cur, ok = m[k]
		require.True(t, ok, "no %q in %v", k, m)
	}

	return cur
}

// ok is a handler answering 200 with no body.
func ok(c *echo.Context) error {
	return c.NoContent(http.StatusOK)
}
