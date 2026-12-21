package protobuf_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	pbcodec "go.saifmahmud.name/pkg/http/httpnegotiation/protobuf"
	"go.saifmahmud.name/pkg/http/httpopenapi"
	"go.saifmahmud.name/pkg/http/httpopenapi/protobuf"
	"go.saifmahmud.name/pkg/http/httprouter"
)

//go:generate sh -c "cd testdata && buf generate && mv gen/acme/v1/messages.pb.go ../messages_test.go && rm -r gen && buf build --as-file-descriptor-set -o descriptors.binpb"

// descriptors parses testdata/descriptors.binpb, the descriptor set with source info the messages were built from.
func descriptors(t *testing.T) *protoregistry.Files {
	t.Helper()

	raw, err := os.ReadFile("testdata/descriptors.binpb")
	require.NoError(t, err)

	var set descriptorpb.FileDescriptorSet

	require.NoError(t, proto.Unmarshal(raw, &set))

	files, err := protodesc.NewFiles(&set)
	require.NoError(t, err)

	return files
}

// allCodecs returns httpnegotiation's core and protobuf codecs, as an app listing both Modules has.
func allCodecs() []httpnegotiation.Codec {
	return []httpnegotiation.Codec{httpnegotiation.JSON{}, httpnegotiation.Text{}, pbcodec.Codec{}, pbcodec.JSONCodec{}}
}

// router builds a router as build does, failing the test on an error.
func router(t *testing.T, files *protoregistry.Files, register func(g *httpopenapi.Group)) *echo.Echo {
	t.Helper()

	e, err := build(files, register)
	require.NoError(t, err)

	return e
}

// build builds a router by hand with a Document described through a protobuf Source over files, with every codec,
// whose one handler registers its routes through register.
func build(files *protoregistry.Files, register func(g *httpopenapi.Group)) (*echo.Echo, error) {
	doc := httpopenapi.New(httpopenapi.Params{
		Spec:    httpopenapi.Spec{Settings: httpopenapi.Settings{Title: "api"}},
		Codecs:  allCodecs(),
		Sources: []httpopenapi.SchemaSource{protobuf.NewSource(protobuf.Params{Descriptors: files})},
	})

	h := httprouter.RegisterFunc(func(g *echo.Group) { register(doc.On(g)) })

	return httprouter.NewProvider(httprouter.ProviderParams{Codecs: allCodecs()})(
		httprouter.Spec{},
		[]httprouter.Handler{doc, h},
	)
}

// fetch returns the body of the document h serves at the default path.
func fetch(t *testing.T, h http.Handler) []byte {
	t.Helper()

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, httpopenapi.DefaultPath, nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	return w.Body.Bytes()
}

// load loads the document h serves with its references resolved, requiring a valid OpenAPI 3.1 document.
func load(t *testing.T, h http.Handler) *openapi3.T {
	t.Helper()

	body := fetch(t, h)

	doc, err := openapi3.NewLoader().LoadFromData(body)
	require.NoError(t, err)
	require.NoError(t, doc.Validate(t.Context()), string(body))

	return doc
}

// raw returns the document h serves decoded into plain values.
func raw(t *testing.T, h http.Handler) map[string]any {
	t.Helper()

	var doc map[string]any

	require.NoError(t, json.Unmarshal(fetch(t, h), &doc))

	return doc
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

// recordingHandler returns a handler that registers its routes through d's recording group over its own.
func recordingHandler(d *httpopenapi.Document, register func(g *httpopenapi.Group)) httprouter.Handler {
	return httprouter.RegisterFunc(func(g *echo.Group) { register(d.On(g)) })
}

// reflectType returns T's type.
func reflectType[T any]() reflect.Type {
	return reflect.TypeFor[T]()
}
