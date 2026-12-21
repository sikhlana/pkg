package httpopenapi_test

import (
	"encoding/json"
	"fmt"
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
	doc := httpopenapi.New(
		httpopenapi.Params{Spec: httpopenapi.Spec{Settings: httpopenapi.Settings{Title: "Sites"}}, Codecs: codecs},
	)

	sitesHandler := httprouter.RegisterFunc(func(g *echo.Group) {
		doc.On(g).GET("/sites/:id", ok, httpopenapi.Responds[site](http.StatusOK))
	})

	e, err := httprouter.NewProvider(
		httprouter.ProviderParams{Codecs: codecs},
	)(
		httprouter.Spec{},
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

// security returns the security of the GET operation at path in the document h serves, as plain values.
func security(t *testing.T, h http.Handler, path string) any {
	t.Helper()

	op, ok := at(t, raw(t, h), "paths", path, "get").(map[string]any)
	require.True(t, ok)

	return op["security"]
}

// decodedJSON returns s decoded into plain values.
func decodedJSON(t *testing.T, s string) any {
	t.Helper()

	var v any

	require.NoError(t, json.Unmarshal([]byte(s), &v))

	return v
}

func TestGuardedOperationDocumentsItsSecurity(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{},
		recording(func(g *httpopenapi.Group) {
			g.GET("/both", ok, httpopenapi.Guarded(requiredGuard("api", "key.acme_pat", "jwt.auth")))
			g.GET("/optional", ok, httpopenapi.Guarded(optionalGuard("public", "jwt.auth")))
		}),
		recording(func(g *httpopenapi.Group) {
			g.GET("/admin", ok, httpopenapi.Guarded(requiredGuard("admin", "jwt.auth")))
			g.GET("/group-only", ok)
		}, httpopenapi.Guarded(requiredGuard("api", "key.acme_pat", "jwt.auth"))),
		func(d *httpopenapi.Document) httprouter.Handler {
			return httprouter.RegisterFunc(func(g *echo.Group) {
				g.Use(requiredGuard("used", "jwt.auth").Middleware())
				d.On(g).GET("/used", ok)
			})
		},
	)

	doc := load(t, e, httpopenapi.DefaultPath)

	require.Len(t, doc.Components.SecuritySchemes, 2)
	assert.Equal(t, "http", doc.Components.SecuritySchemes["jwt.auth"].Value.Type)
	assert.Equal(t, "bearer", doc.Components.SecuritySchemes["key.acme_pat"].Value.Scheme)
	assert.Equal(t, "key.acme_pat", doc.Components.SecuritySchemes["key.acme_pat"].Value.BearerFormat)

	assert.Equal(t, decodedJSON(t, `[{"jwt.auth": []}, {"key.acme_pat": []}]`),
		security(t, e, "/both"), "one requirement per scheme, sorted by name")
	assert.Equal(t, decodedJSON(t, `[{"jwt.auth": []}, {}]`),
		security(t, e, "/optional"), "an optional guard adds the empty requirement")
	assert.Equal(t, decodedJSON(t, `[{"jwt.auth": []}]`),
		security(t, e, "/admin"), "the schemes the group's guard and the route's share")
	assert.Equal(t, decodedJSON(t, `[{"jwt.auth": []}, {"key.acme_pat": []}]`),
		security(t, e, "/group-only"))
	assert.Nil(t, security(t, e, "/used"), "middleware added with Use isn't documented")
}

func TestGuardedDocumentIsTheSameOnEveryReplica(t *testing.T) {
	t.Parallel()

	handlers := func() []handler {
		return []handler{recording(func(g *httpopenapi.Group) {
			g.GET("/a", ok, httpopenapi.Guarded(requiredGuard("api", "key.acme_pat", "jwt.auth", "jwt.services")))
			g.GET("/b", ok, httpopenapi.Guarded(optionalGuard("public", "jwt.services", "jwt.auth")))
		}, httpopenapi.Guarded(optionalGuard("group", "jwt.auth", "jwt.services", "key.acme_pat")))}
	}

	first := get(t, router(t, httpopenapi.Params{}, handlers()...), httpopenapi.DefaultPath, nil)
	second := get(t, router(t, httpopenapi.Params{}, handlers()...), httpopenapi.DefaultPath, nil)

	require.Equal(t, http.StatusOK, first.Code)
	assert.Equal(t, first.Body.String(), second.Body.String())
	assert.Equal(t, first.Header().Get("ETag"), second.Header().Get("ETag"))
}

func TestRouteNoRequestCanPassFailsStartup(t *testing.T) {
	t.Parallel()

	_, _, err := standalone(httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/sites", ok, httpopenapi.Guarded(requiredGuard("api", "key.acme_pat")))
	}, httpopenapi.Guarded(optionalGuard("public", "jwt.auth"))))

	require.ErrorIs(t, err, httprouter.ErrRouteRegistration)
	require.ErrorIs(t, err, httpopenapi.ErrUnreachableRoute)
	require.ErrorContains(t, err, "GET /sites")

	_, _, err = standalone(httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/sites", ok, httpopenapi.Guarded(optionalGuard("api", "key.acme_pat")))
	}, httpopenapi.Guarded(optionalGuard("public", "jwt.auth"))))

	require.NoError(t, err, "a route whose guards are all optional passes a request without credentials")
}

func TestGuardedOperationDocumentsIts401(t *testing.T) {
	t.Parallel()

	doc := document(t, recording(func(g *httpopenapi.Group) {
		g.GET("/optional", ok, httpopenapi.Guarded(optionalGuard("public", "jwt.auth")))
		g.GET("/own", ok, httpopenapi.Guarded(requiredGuard("api", "jwt.auth")),
			httpopenapi.Responds[conflict](http.StatusUnauthorized))
		g.GET("/open", ok)
	}))

	assert.Equal(t, "#/components/schemas/Problem",
		problemRef(t, operation(t, doc, http.MethodGet, "/optional").Responses.Status(http.StatusUnauthorized)))
	assert.Equal(t, "#/components/schemas/httpopenapi_test.conflict",
		operation(t, doc, http.MethodGet, "/own").Responses.Status(http.StatusUnauthorized).
			Value.Content["application/json"].Schema.Ref, "the route's own 401")
	assert.Nil(t, operation(t, doc, http.MethodGet, "/open").Responses.Status(http.StatusUnauthorized))
}

func TestMalformedSecuritySchemeFailsStartup(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		scheme string
		def    json.RawMessage
	}{
		{"a bad name", "bad name", bearer("")},
		{"not an object", "jwt.auth", json.RawMessage(`"bearer"`)},
		{"not a valid scheme", "jwt.auth", json.RawMessage(`{"type": "bearer"}`)},
		{"not JSON", "jwt.auth", json.RawMessage(`{`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			g := &guard{name: "api", schemes: map[string]json.RawMessage{tc.scheme: tc.def}}

			_, _, err := standalone(httpopenapi.Params{}, recording(func(r *httpopenapi.Group) {
				r.GET("/sites", ok, httpopenapi.Guarded(g))
			}))

			require.ErrorIs(t, err, httprouter.ErrRouteRegistration)
			require.ErrorIs(t, err, httpopenapi.ErrInvalidSecurityScheme)
			require.ErrorContains(t, err, fmt.Sprintf("%q", tc.scheme))
			require.ErrorContains(t, err, "GET /sites")
		})
	}
}

func TestTwoDefinitionsOfOneSchemeFailStartup(t *testing.T) {
	t.Parallel()

	withFormat := &guard{name: "a", schemes: map[string]json.RawMessage{"jwt.auth": bearer("JWT")}}
	without := &guard{name: "b", schemes: map[string]json.RawMessage{"jwt.auth": bearer("")}}

	_, _, err := standalone(httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/a", ok, httpopenapi.Guarded(withFormat))
		g.GET("/b", ok, httpopenapi.Guarded(without))
	}))

	require.ErrorIs(t, err, httprouter.ErrRouteRegistration)
	require.ErrorIs(t, err, httpopenapi.ErrSecuritySchemeClash)
	require.ErrorContains(t, err, `"jwt.auth"`)
	require.ErrorContains(t, err, "GET /a")
	require.ErrorContains(t, err, "GET /b")
}

func TestMemberOrderDoesNotClash(t *testing.T) {
	t.Parallel()

	a := &guard{name: "a", schemes: map[string]json.RawMessage{
		"jwt.auth": json.RawMessage(`{"type": "http", "scheme": "bearer"}`),
	}}
	b := &guard{name: "b", schemes: map[string]json.RawMessage{
		"jwt.auth": json.RawMessage(`{"scheme": "bearer", "type": "http"}`),
	}}

	doc := document(t, recording(func(g *httpopenapi.Group) {
		g.GET("/a", ok, httpopenapi.Guarded(a))
		g.GET("/b", ok, httpopenapi.Guarded(b))
	}))

	assert.Len(t, doc.Components.SecuritySchemes, 1)
	assert.Contains(t, doc.Components.SecuritySchemes, "jwt.auth")
}

func TestUnguardedDocumentHasNoSecuritySchemes(t *testing.T) {
	t.Parallel()

	components, ok := at(t, raw(t, router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/sites", ok)
	}))), "components").(map[string]any)

	require.True(t, ok)
	assert.NotContains(t, components, "securitySchemes")
}
