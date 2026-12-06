package httpopenapi_test

import (
	"io"
	"net/http"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httpopenapi"
)

// formCodec decodes form bodies into any struct and writes nothing, as a decode-only codec does.
type formCodec struct{}

func (formCodec) MediaTypes() []string        { return []string{"application/x-www-form-urlencoded"} }
func (formCodec) ContentType() string         { return "" }
func (formCodec) CanDecode(any) bool          { return true }
func (formCodec) CanEncode(any) bool          { return true }
func (formCodec) Decode(io.Reader, any) error { return nil }
func (formCodec) Encode(io.Writer, any) error { return nil }

func TestMediaTypesStructBody(t *testing.T) {
	t.Parallel()

	codecs := append(coreCodecs(), formCodec{})

	doc := load(t, router(t, httpopenapi.Params{Codecs: codecs}, recording(func(g *httpopenapi.Group) {
		g.POST("/sites", ok, httpopenapi.Accepts[*site](), httpopenapi.Responds[site](http.StatusCreated))
	})), httpopenapi.DefaultPath)

	op := operation(t, doc, http.MethodPost, "/sites")

	assert.Equal(t, []string{"application/json", "application/x-www-form-urlencoded"},
		slices.Sorted(slices.Values(keys(op.RequestBody.Value.Content))))
	assert.Equal(t, []string{"application/json"}, keys(op.Responses.Status(http.StatusCreated).Value.Content))
}

func TestMediaTypesWithoutCodecs(t *testing.T) {
	t.Parallel()

	doc := load(
		t,
		router(t, httpopenapi.Params{Codecs: []httpnegotiation.Codec{}}, recording(func(g *httpopenapi.Group) {
			g.GET("/sites", ok, httpopenapi.Responds[site](http.StatusOK))
		})),
		httpopenapi.DefaultPath,
	)

	assert.Empty(t, operation(t, doc, http.MethodGet, "/sites").Responses.Status(http.StatusOK).Value.Content)
	assert.Contains(t, doc.Components.Schemas, "httpopenapi_test.site")
}

// note is a body Text can decode, through its body field, as well as JSON.
type note struct {
	Text string `body:"" json:"text"`
}

func TestMediaTypesLeaveOutTypeRanges(t *testing.T) {
	t.Parallel()

	assert.True(t, httpnegotiation.Text{}.CanDecode(&note{}))

	doc := document(t, recording(func(g *httpopenapi.Group) {
		g.POST("/notes", ok, httpopenapi.Accepts[note]())
	}))

	assert.Equal(
		t,
		[]string{"application/json"},
		keys(operation(t, doc, http.MethodPost, "/notes").RequestBody.Value.Content),
	)
}
