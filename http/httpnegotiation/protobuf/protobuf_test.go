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

var _ httpnegotiation.Codec = protobuf.Codec{}

// encode returns m's protobuf encoding.
func encode(t *testing.T, m proto.Message) []byte {
	t.Helper()

	b, err := proto.Marshal(m)
	require.NoError(t, err)

	return b
}

// newNegotiator returns a Negotiator with the protobuf codec.
func newNegotiator(t *testing.T) *httpnegotiation.Negotiator {
	t.Helper()

	n, err := httpnegotiation.NewNegotiator(protobuf.Codec{})
	require.NoError(t, err)

	return n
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

// respond answers a GET with the given Accept through a Negotiator with the protobuf codec.
func respond(t *testing.T, accept string, v any) (*httptest.ResponseRecorder, error) {
	t.Helper()

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r = r.WithContext(httpnegotiation.NewContext(r.Context(), newNegotiator(t)))

	if accept != "" {
		r.Header.Set("Accept", accept)
	}

	rec := httptest.NewRecorder()

	return rec, httpnegotiation.Respond(exchange{r: r, w: rec}, http.StatusOK, v)
}

func TestProtobufBindEachClaimedType(t *testing.T) {
	for _, contentType := range []string{"application/x-protobuf", "application/protobuf", "application/vnd.google.protobuf"} {
		t.Run(contentType, func(t *testing.T) {
			r := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/",
				bytes.NewReader(encode(t, wrapperspb.String("a"))),
			)
			r.Header.Set("Content-Type", contentType)

			var got wrapperspb.StringValue

			claimed, err := newNegotiator(t).Bind(r, &got)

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
	r := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/",
		bytes.NewReader(encode(t, wrapperspb.String("a"))),
	)
	r.Header.Set("Content-Type", "application/x-protobuf")

	var got struct {
		Value string
	}

	_, err := newNegotiator(t).Bind(r, &got)

	require.ErrorIs(t, err, httpnegotiation.ErrUnsupportedMediaType)
}

func TestProtobufMalformedBody(t *testing.T) {
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", bytes.NewReader([]byte{0xff}))
	r.Header.Set("Content-Type", "application/x-protobuf")

	_, err := newNegotiator(t).Bind(r, &wrapperspb.StringValue{})

	require.ErrorIs(t, err, httpnegotiation.ErrMalformedBody)
}

func TestProtobufSupports(t *testing.T) {
	assert.True(t, protobuf.Codec{}.Supports(&wrapperspb.StringValue{}))
	assert.False(t, protobuf.Codec{}.Supports(struct{}{}))
	assert.False(t, protobuf.Codec{}.Supports(wrapperspb.StringValue{}))
}

func TestProtobufNotMessage(t *testing.T) {
	require.ErrorIs(t, protobuf.Codec{}.Decode(bytes.NewReader(nil), &struct{}{}), protobuf.ErrNotMessage)
	require.ErrorIs(t, protobuf.Codec{}.Encode(&bytes.Buffer{}, struct{}{}), protobuf.ErrNotMessage)
}

func TestProtobufRespond(t *testing.T) {
	for name, accept := range map[string]string{
		"x-protobuf":     "application/x-protobuf",
		"protobuf":       "application/protobuf",
		"vnd":            "application/vnd.google.protobuf",
		"preferred by q": "application/json;q=0.5, application/x-protobuf",
	} {
		t.Run(name, func(t *testing.T) {
			rec, err := respond(t, accept, wrapperspb.String("a"))

			require.NoError(t, err)
			assert.Equal(t, "application/x-protobuf", rec.Header().Get("Content-Type"))

			var got wrapperspb.StringValue

			require.NoError(t, proto.Unmarshal(rec.Body.Bytes(), &got))
			assert.Equal(t, "a", got.GetValue())
		})
	}
}

func TestProtobufRespondJSONByDefault(t *testing.T) {
	for _, accept := range []string{"", "*/*", "text/html,application/xhtml+xml,*/*;q=0.8"} {
		t.Run(accept, func(t *testing.T) {
			rec, err := respond(t, accept, wrapperspb.String("a"))

			require.NoError(t, err)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		})
	}
}

func TestProtobufRespondPlainStructGetsJSON(t *testing.T) {
	rec, err := respond(t, "application/x-protobuf, application/json;q=0.9", map[string]string{"name": "a"})

	require.NoError(t, err)
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	assert.JSONEq(t, `{"name":"a"}`, rec.Body.String())
}
