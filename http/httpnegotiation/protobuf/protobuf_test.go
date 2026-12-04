package protobuf_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/sikhlana/pkg/http/httpnegotiation"
	"github.com/sikhlana/pkg/http/httpnegotiation/protobuf"
)

var _ httpnegotiation.OrderedCodec = protobuf.Codec{}

// encode returns m's protobuf encoding.
func encode(t *testing.T, m proto.Message) []byte {
	t.Helper()

	b, err := proto.Marshal(m)
	require.NoError(t, err)

	return b
}

// newNegotiator returns a Negotiator with the given codecs.
func newNegotiator(t *testing.T, codecs ...httpnegotiation.Codec) *httpnegotiation.Negotiator {
	t.Helper()

	n, err := httpnegotiation.NewNegotiator(codecs...)
	require.NoError(t, err)

	return n
}

// all returns the codecs the core and protobuf modules plug in.
func all() []httpnegotiation.Codec {
	return []httpnegotiation.Codec{
		httpnegotiation.JSON{},
		httpnegotiation.Text{},
		protobuf.Codec{},
		protobuf.JSONCodec{},
	}
}

// newRequest returns a POST with body and the Content-Type contentType.
func newRequest(t *testing.T, contentType string, body []byte) *http.Request {
	t.Helper()

	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", bytes.NewReader(body))
	r.Header.Set("Content-Type", contentType)

	return r
}

// exchange is an Exchange over a request and a recorder.
type exchange struct {
	r *http.Request
	w http.ResponseWriter
}

func (x exchange) Request() *http.Request {
	return x.r
}

func (x exchange) Response() http.ResponseWriter {
	return x.w
}

// respond answers a GET with the given Accept, when non-empty, through n.
func respond(t *testing.T, n *httpnegotiation.Negotiator, accept string, v any) (*httptest.ResponseRecorder, error) {
	t.Helper()

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r = r.WithContext(httpnegotiation.NewContext(r.Context(), n))

	if accept != "" {
		r.Header.Set("Accept", accept)
	}

	rec := httptest.NewRecorder()

	return rec, httpnegotiation.Respond(exchange{r: r, w: rec}, http.StatusOK, v)
}

func TestProtobufDeclares(t *testing.T) {
	c := protobuf.Codec{}

	assert.Equal(t, "application/x-protobuf", c.ContentType())
	assert.Equal(t, 10, c.Order())
	assert.True(t, c.CanDecode(&wrapperspb.StringValue{}))
	assert.True(t, c.CanEncode(&wrapperspb.StringValue{}))
	assert.False(t, c.CanDecode(&struct{}{}))
	assert.False(t, c.CanEncode(struct{}{}))
}

func TestProtobufBindEachClaimedType(t *testing.T) {
	for _, contentType := range []string{"application/x-protobuf", "application/protobuf", "application/vnd.google.protobuf"} {
		t.Run(contentType, func(t *testing.T) {
			var got wrapperspb.StringValue

			claimed, err := newNegotiator(t, all()...).Bind(
				newRequest(t, contentType, encode(t, wrapperspb.String("a"))),
				&got,
			)

			require.NoError(t, err)
			assert.True(t, claimed)
			assert.Equal(t, "a", got.GetValue())
		})
	}
}

func TestProtobufMergesIntoSetFields(t *testing.T) {
	got := &durationpb.Duration{Nanos: 5}

	require.NoError(t, protobuf.Codec{}.Decode(bytes.NewReader(encode(t, &durationpb.Duration{Seconds: 7})), got))
	assert.Equal(t, int64(7), got.GetSeconds())
	assert.Equal(t, int32(5), got.GetNanos())
}

func TestProtobufBindPlainStruct(t *testing.T) {
	var got struct {
		Value string
	}

	_, err := newNegotiator(t, all()...).Bind(
		newRequest(t, "application/x-protobuf", encode(t, wrapperspb.String("a"))),
		&got,
	)

	require.ErrorIs(t, err, httpnegotiation.ErrUnsupportedMediaType)

	e, ok := err.(*httpnegotiation.Error) //nolint:errorlint // Bind returns the *Error itself.

	require.True(t, ok)
	assert.Equal(t, []string{"application/json"}, e.Types)
}

func TestProtobufMalformedBody(t *testing.T) {
	_, err := newNegotiator(t, all()...).Bind(
		newRequest(t, "application/x-protobuf", []byte{0xff}),
		&wrapperspb.StringValue{},
	)

	require.ErrorIs(t, err, httpnegotiation.ErrMalformedBody)
}

func TestProtobufNotMessage(t *testing.T) {
	for name, c := range map[string]httpnegotiation.Codec{"binary": protobuf.Codec{}, "JSON": protobuf.JSONCodec{}} {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, c.Decode(bytes.NewReader(nil), &struct{}{}), protobuf.ErrNotMessage)
			require.ErrorIs(t, c.Encode(&bytes.Buffer{}, struct{}{}), protobuf.ErrNotMessage)
		})
	}
}

func TestProtobufRespond(t *testing.T) {
	for name, accept := range map[string]string{
		"x-protobuf":     "application/x-protobuf",
		"protobuf":       "application/protobuf",
		"vnd":            "application/vnd.google.protobuf",
		"preferred by q": "application/json;q=0.5, application/x-protobuf",
	} {
		t.Run(name, func(t *testing.T) {
			rec, err := respond(t, newNegotiator(t, all()...), accept, wrapperspb.String("a"))

			require.NoError(t, err)
			assert.Equal(t, "application/x-protobuf", rec.Header().Get("Content-Type"))

			var got wrapperspb.StringValue

			require.NoError(t, proto.Unmarshal(rec.Body.Bytes(), &got))
			assert.Equal(t, "a", got.GetValue())
		})
	}
}

func TestProtobufNotListed(t *testing.T) {
	n := newNegotiator(t, httpnegotiation.JSON{}, httpnegotiation.Text{})

	_, err := respond(t, n, "application/x-protobuf", wrapperspb.String("a"))

	require.ErrorIs(t, err, httpnegotiation.ErrNotAcceptable)

	r := newRequest(t, "application/x-protobuf", encode(t, wrapperspb.String("a")))

	assert.False(t, n.Claims(r))
}

func TestOpenAccept(t *testing.T) {
	n := newNegotiator(t, all()...)

	for _, accept := range []string{"", "*/*", "text/html,application/xhtml+xml,*/*;q=0.8"} {
		t.Run("message/"+accept, func(t *testing.T) {
			rec, err := respond(t, n, accept, wrapperspb.String("a"))

			require.NoError(t, err)
			assert.Equal(t, "application/x-protobuf", rec.Header().Get("Content-Type"))
		})

		t.Run("plain struct/"+accept, func(t *testing.T) {
			rec, err := respond(t, n, accept, map[string]string{"name": "a"})

			require.NoError(t, err)
			assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
			assert.JSONEq(t, `{"name":"a"}`, rec.Body.String())
		})
	}
}

func TestOpenAcceptClientListingOrder(t *testing.T) {
	rec, err := respond(t, newNegotiator(t, all()...), "application/json, application/x-protobuf", field())

	require.NoError(t, err)
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.JSONEq(t, fieldJSON, rec.Body.String())
}

func TestPlainStructBesideProtojson(t *testing.T) {
	n := newNegotiator(t, all()...)

	for _, accept := range []string{"application/json", "application/x-protobuf, application/json;q=0.9"} {
		t.Run(accept, func(t *testing.T) {
			rec, err := respond(t, n, accept, map[string]string{"name": "a"})

			require.NoError(t, err)
			assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
			assert.JSONEq(t, `{"name":"a"}`, rec.Body.String())
		})
	}
}

func TestChainEndToEnd(t *testing.T) {
	n := newNegotiator(t, all()...)

	t.Run("protojson declines a plain struct", func(t *testing.T) {
		var got struct {
			Name string `json:"name"`
		}

		claimed, err := n.Bind(newRequest(t, "application/json", []byte(`{"name":"a"}`)), &got)

		require.NoError(t, err)
		assert.True(t, claimed)
		assert.Equal(t, "a", got.Name)
	})

	t.Run("protojson takes a plain message", func(t *testing.T) {
		got := field()
		got.Reset()

		claimed, err := n.Bind(
			newRequest(t, "application/json; charset=utf-8", []byte(`{"typeUrl":"t1"}`)),
			got,
		)

		require.NoError(t, err)
		assert.True(t, claimed)
		assert.Equal(t, "t1", got.GetTypeUrl())
	})

	t.Run("a message with its own methods", func(t *testing.T) {
		got := &selfJSON{Field: field()}
		got.Reset()

		_, err := n.Bind(newRequest(t, "application/json", []byte(`{"own":"t1"}`)), got)

		require.NoError(t, err)
		assert.Equal(t, "t1", got.GetName())
	})
}

func TestTextStillBindsBesideProtobuf(t *testing.T) {
	var got struct {
		CSV string `body:""`
	}

	_, err := newNegotiator(t, all()...).Bind(newRequest(t, "text/csv", []byte("a,b")), &got)

	require.NoError(t, err)
	assert.Equal(t, "a,b", got.CSV)
}
