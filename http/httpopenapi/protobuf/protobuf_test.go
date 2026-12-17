package protobuf_test

import (
	"context"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"google.golang.org/protobuf/encoding/protojson"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	pbcodec "go.saifmahmud.name/pkg/http/httpnegotiation/protobuf"
	"go.saifmahmud.name/pkg/http/httpopenapi"
	"go.saifmahmud.name/pkg/http/httpopenapi/protobuf"
	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver"
)

var _ httpopenapi.SchemaSource = (*protobuf.Source)(nil)

// jsonSite wraps a generated Site with the JSON methods a JSON plugin generates, through protojson, so encoding/json
// writes it in protojson's shape wherever it's nested.
type jsonSite struct {
	*Site
}

func (s *jsonSite) MarshalJSON() ([]byte, error) {
	return protojson.Marshal(s.Site)
}

func (s *jsonSite) UnmarshalJSON(b []byte) error {
	s.Site = &Site{}

	return protojson.Unmarshal(b, s.Site)
}

// holder is a struct with a proto field.
type holder struct {
	Site *jsonSite `json:"site"`
}

// plainHolder is a struct with a generated proto field, which encoding/json can't write in protojson's shape.
type plainHolder struct {
	Site *Site `json:"site"`
}

// plainSite is a struct response beside proto ones.
type plainSite struct {
	Host string `json:"host"`
}

// siteRef is the reference to the acme.v1.Site component.
var siteRef = map[string]any{"$ref": "#/components/schemas/acme.v1.Site"}

func TestProtoResponse(t *testing.T) {
	t.Parallel()

	e := router(t, nil, func(g *httpopenapi.Group) {
		g.GET("/sites/:id", ok, httpopenapi.Responds[*Site](http.StatusOK))
	})

	load(t, e)

	doc := raw(t, e)
	site := at(t, doc, "components", "schemas", "acme.v1.Site")

	assert.Equal(
		t,
		siteRef,
		at(t, doc, "paths", "/sites/{id}", "get", "responses", "200", "content", "application/json", "schema"),
	)
	assert.ElementsMatch(t,
		[]string{"id", "host", "address", "state", "createdAt", "labels", "parent", "free", "seats"},
		slices.Collect(maps.Keys(at(t, site, "properties").(map[string]any))))
	assert.Equal(t, []any{"STATE_UNSPECIFIED", "STATE_ACTIVE"}, at(t, site, "properties", "state", "enum"))
	assert.Equal(t, map[string]any{"$ref": "#/components/schemas/acme.v1.Site"}, at(t, site, "properties", "parent"))
	assert.Contains(t, at(t, doc, "components", "schemas"), "acme.v1.Address")
}

func TestProtoSliceOfMessages(t *testing.T) {
	t.Parallel()

	e := router(t, nil, func(g *httpopenapi.Group) {
		g.GET("/sites", ok, httpopenapi.Responds[[]*jsonSite](http.StatusOK))
	})

	load(t, e)

	doc := raw(t, e)

	assert.Equal(t, map[string]any{"type": "array", "items": siteRef},
		at(t, doc, "paths", "/sites", "get", "responses", "200", "content", "application/json", "schema"))
	assert.NotContains(t, at(t, doc, "components", "schemas", "acme.v1.Site", "properties"), "CreatedAt")
}

func TestProtoStructWithProtoField(t *testing.T) {
	t.Parallel()

	e := router(t, nil, func(g *httpopenapi.Group) {
		g.GET("/holder", ok, httpopenapi.Responds[holder](http.StatusOK))
	})

	load(t, e)

	assert.Equal(t, map[string]any{"anyOf": []any{siteRef, map[string]any{"type": "null"}}},
		at(t, raw(t, e), "components", "schemas", "protobuf_test.holder", "properties", "site"))
}

func TestProtoNestedMessageWithoutJSONMethodsFailsStartup(t *testing.T) {
	t.Parallel()

	for name, option := range map[string]httpopenapi.RouteOption{
		"slice":   httpopenapi.Responds[[]*Site](http.StatusOK),
		"map":     httpopenapi.Responds[map[string]*Site](http.StatusOK),
		"field":   httpopenapi.Responds[plainHolder](http.StatusOK),
		"request": httpopenapi.Accepts[plainHolder](),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := build(nil, func(g *httpopenapi.Group) { g.POST("/sites", ok, option) })

			require.ErrorIs(t, err, httprouter.ErrRouteRegistration)
			require.ErrorIs(t, err, httpopenapi.ErrNestedProtoWithoutJSON)
			require.ErrorContains(t, err, "POST /sites")
			require.ErrorContains(t, err, "acme.v1.Site")
		})
	}
}

func TestProtoCommentsAsDescriptions(t *testing.T) {
	t.Parallel()

	e := router(t, descriptors(t), func(g *httpopenapi.Group) {
		g.GET("/sites/:id", ok, httpopenapi.Responds[Site](http.StatusOK))
	})

	load(t, e)

	site := at(t, raw(t, e), "components", "schemas", "acme.v1.Site")

	assert.Equal(t, "A site served by the platform.", at(t, site, "description"))
	assert.Equal(t, "The host the site is served on.", at(t, site, "properties", "host", "description"))
}

func TestProtoDescribedReference(t *testing.T) {
	t.Parallel()

	e := router(t, descriptors(t), func(g *httpopenapi.Group) {
		g.GET("/sites/:id", ok, httpopenapi.Responds[*Site](http.StatusOK))
	})

	doc := load(t, e)

	assert.Equal(t, map[string]any{
		"allOf":       []any{map[string]any{"$ref": "#/components/schemas/acme.v1.Address"}},
		"description": "Where the site's owner is based.",
	}, at(t, raw(t, e), "components", "schemas", "acme.v1.Site", "properties", "address"))
	assert.Equal(t, "A postal address.", doc.Components.Schemas["acme.v1.Address"].Value.Description)
}

func TestProtoMediaTypes(t *testing.T) {
	t.Parallel()

	want := []string{
		"application/json",
		"application/protobuf",
		"application/vnd.google.protobuf",
		"application/x-protobuf",
	}

	e := router(t, nil, func(g *httpopenapi.Group) {
		g.POST("/pointer", ok, httpopenapi.Accepts[*Site](), httpopenapi.Responds[*Site](http.StatusOK))
		g.POST("/value", ok, httpopenapi.Accepts[Site](), httpopenapi.Responds[Site](http.StatusOK))
		g.GET("/plain", ok, httpopenapi.Responds[plainSite](http.StatusOK))
	})

	doc := load(t, e)

	for _, path := range []string{"/pointer", "/value"} {
		op := doc.Paths.Value(path).Post

		assert.Equal(t, want, slices.Sorted(maps.Keys(op.RequestBody.Value.Content)), path)
		assert.Equal(t, want, slices.Sorted(maps.Keys(op.Responses.Status(http.StatusOK).Value.Content)), path)
	}

	assert.Equal(t, []string{"application/json"},
		slices.Sorted(maps.Keys(doc.Paths.Value("/plain").Get.Responses.Status(http.StatusOK).Value.Content)))
}

func TestProtoSourceDescribesOnlyMessages(t *testing.T) {
	t.Parallel()

	d := protobuf.NewSource(protobuf.Params{}).ForDocument()

	_, ok := d.Describes(reflectType[plainSite]())
	assert.False(t, ok)

	name, ok := d.Describes(reflectType[Site]())
	assert.True(t, ok)
	assert.Equal(t, "acme.v1.Site", name)

	_, err := d.Describe(reflectType[plainSite]())
	require.ErrorIs(t, err, protobuf.ErrNotMessage)
}

// servers is what a test injects to reach the named servers.
type servers struct {
	fx.In

	API   *httpserver.Server `name:"httpserver:server:api"`
	Admin *httpserver.Server `name:"httpserver:server:admin"`
}

func TestModuleTwoServersKeepSeparateComponents(t *testing.T) {
	t.Parallel()

	var s servers

	cfg := func() httprouter.Spec {
		return httprouter.Spec{
			Config: httprouter.Config{Config: httpserver.Config{Host: "127.0.0.1", ShutdownTimeout: time.Second}},
		}
	}

	sites := func(d *httpopenapi.Document) httprouter.Handler {
		return recordingHandler(
			d,
			func(g *httpopenapi.Group) { g.GET("/sites", ok, httpopenapi.Responds[*Site](http.StatusOK)) },
		)
	}

	addresses := func(d *httpopenapi.Document) httprouter.Handler {
		return recordingHandler(d, func(g *httpopenapi.Group) {
			g.GET("/addresses", ok, httpopenapi.Responds[*Address](http.StatusOK))
		})
	}

	app := fxtest.New(t,
		httpserver.Module, httprouter.Module, httpnegotiation.Module, pbcodec.Module, protobuf.Module,
		protobuf.WithDescriptors(descriptors(t)),
		fx.Supply(slog.New(slog.DiscardHandler)),
		httpopenapi.ProvideServer("api", cfg, nil, sites),
		httpopenapi.ProvideServer("admin", cfg, nil, addresses),
		fx.Populate(&s),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	api := served(t, s.API)
	admin := served(t, s.Admin)

	assert.Contains(t, api.Components.Schemas, "acme.v1.Site")
	assert.Contains(t, api.Components.Schemas, "acme.v1.Address")
	assert.NotContains(t, admin.Components.Schemas, "acme.v1.Site")
	assert.Equal(t, "A postal address.", admin.Components.Schemas["acme.v1.Address"].Value.Description)
}

// served serves srv until the test ends and loads the document it serves.
func served(t *testing.T, srv *httpserver.Server) *openapi3.T {
	t.Helper()

	require.NoError(t, srv.Listen(t.Context()))

	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	done := make(chan error, 1)

	go func() { done <- srv.Serve(ctx) }()

	t.Cleanup(func() {
		cancel()
		require.NoError(t, <-done)
	})

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"http://"+srv.Addr().String()+httpopenapi.DefaultPath,
		nil,
	)
	require.NoError(t, err)

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)

	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))

	doc, err := openapi3.NewLoader().LoadFromData(body)
	require.NoError(t, err)
	require.NoError(t, doc.Validate(t.Context()))

	return doc
}
