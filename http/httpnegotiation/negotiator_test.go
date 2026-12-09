package httpnegotiation_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/codec"
	"go.saifmahmud.name/pkg/http/httpnegotiation"
)

func TestNegotiatorChain(t *testing.T) {
	n := newNegotiator(t, append(core(), protoLike{})...)

	t.Run("protojson declines a plain struct", func(t *testing.T) {
		var got struct {
			Name string `json:"name"`
		}

		claimed, err := n.Bind(newRequest(t, "application/json", `{"name":"a"}`), &got)

		require.NoError(t, err)
		assert.True(t, claimed)
		assert.Equal(t, "a", got.Name)
	})

	t.Run("protojson takes a message", func(t *testing.T) {
		var got message

		claimed, err := n.Bind(newRequest(t, "application/json", `{"proto":"a"}`), &got)

		require.NoError(t, err)
		assert.True(t, claimed)
		assert.Equal(t, "proto:a", got.Name)
	})
}

func TestNegotiatorDeclineLeavesBodyUnread(t *testing.T) {
	r := newRequest(t, "application/json", `{"by":"json"}`)
	n := newNegotiator(t, protoLike{}, httpnegotiation.JSON{})

	var got record

	_, err := n.Bind(r, &got)

	require.NoError(t, err)
	assert.Equal(t, "json", got.By, "the standard JSON codec read the whole body after protojson declined")
}

func TestOrderReordersCodec(t *testing.T) {
	n := newNegotiator(t,
		claimingCodec{name: "plugged", claims: []string{"application/json"}, contentType: "application/json"},
		httpnegotiation.Ordered(-1, httpnegotiation.JSON{}),
	)

	var got record

	_, err := n.Bind(newRequest(t, "application/json", `{"by":"json"}`), &got)

	require.NoError(t, err)
	assert.Equal(t, "json", got.By)
}

func TestOrderedUnwraps(t *testing.T) {
	o := httpnegotiation.Ordered(5, httpnegotiation.Ordered(1, httpnegotiation.JSON{}))

	assert.Equal(t, 5, o.Order())
	assert.Equal(t, httpnegotiation.Ordered(5, httpnegotiation.JSON{}), o)
}

func TestOrderDefaultsToZero(t *testing.T) {
	n := newNegotiator(t, httpnegotiation.JSON{}, testCodec{}, protoLike{})

	assert.Equal(t, []httpnegotiation.Codec{testCodec{}, protoLike{}, httpnegotiation.JSON{}}, n.Codecs())
}

func TestOrderTiesBrokenByWrittenType(t *testing.T) {
	a := claimingCodec{name: "a", claims: []string{"application/x-b"}, contentType: "application/x-a"}
	b := claimingCodec{name: "b", claims: []string{"application/x-a"}, contentType: "application/x-b"}
	decodeOnly := claimingCodec{name: "c", claims: []string{"application/x-c"}}

	for name, codecs := range map[string][]httpnegotiation.Codec{
		"given in order": {a, b, decodeOnly},
		"given reversed": {decodeOnly, b, a},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, []httpnegotiation.Codec{a, b, decodeOnly}, newNegotiator(t, codecs...).Codecs())
		})
	}
}

func TestOrderTiesSameWrittenTypeBrokenByFirstClaim(t *testing.T) {
	patch := claimingCodec{
		name:        "patch",
		claims:      []string{"application/merge-patch+json"},
		contentType: "application/json",
	}
	problem := claimingCodec{
		name:        "problem",
		claims:      []string{"application/problem+json"},
		contentType: "application/json",
	}

	for name, codecs := range map[string][]httpnegotiation.Codec{
		"given in order": {patch, problem},
		"given reversed": {problem, patch},
	} {
		for _, accept := range []string{"", "*/*"} {
			t.Run(name+"/"+accept, func(t *testing.T) {
				rec, err := respond(t, newNegotiator(t, codecs...), accept, http.StatusOK, struct{}{})

				require.NoError(t, err)
				assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
				assert.Equal(t, "patch", rec.Body.String())
			})
		}
	}
}

func TestNegotiatorEqualOrdersOverlap(t *testing.T) {
	for name, tt := range map[string]struct {
		codecs    []httpnegotiation.Codec
		mediaType string
		names     []string
	}{
		"same type": {
			codecs: []httpnegotiation.Codec{
				httpnegotiation.Ordered(5, httpnegotiation.JSON{}),
				httpnegotiation.Ordered(5, protoLike{}),
			},
			mediaType: "application/json",
			names:     []string{"codec.JSON", "httpnegotiation_test.protoLike"},
		},
		"cased": {
			codecs: []httpnegotiation.Codec{
				httpnegotiation.JSON{},
				httpnegotiation.Ordered(100, claimingCodec{claims: []string{"Application/JSON"}}),
			},
			mediaType: "application/json",
			names:     []string{"codec.JSON", "httpnegotiation_test.claimingCodec"},
		},
		"wildcard and exact": {
			codecs: []httpnegotiation.Codec{
				httpnegotiation.Text{},
				httpnegotiation.Ordered(100, claimingCodec{claims: []string{"text/csv"}}),
			},
			mediaType: "text/csv",
			names:     []string{"httpnegotiation.Text", "httpnegotiation_test.claimingCodec"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := httpnegotiation.NewNegotiator(tt.codecs...)

			require.ErrorIs(t, err, httpnegotiation.ErrDuplicateMediaType)
			assert.Contains(t, err.Error(), `"`+tt.mediaType+`"`)

			for _, n := range tt.names {
				assert.Contains(t, err.Error(), n)
			}
		})
	}
}

func TestNegotiatorDifferentOrdersShareType(t *testing.T) {
	_, err := httpnegotiation.NewNegotiator(
		httpnegotiation.Text{},
		claimingCodec{claims: []string{"text/csv", "text/csv"}},
	)

	require.NoError(t, err)
}

func TestNegotiatorLeavesOutNil(t *testing.T) {
	n := newNegotiator(t,
		nil,
		(*testCodecPtr)(nil),
		httpnegotiation.Ordered(1, nil),
		httpnegotiation.Ordered(1, (*testCodecPtr)(nil)),
		claimingCodec{},
		testCodec{},
	)

	assert.Equal(t, []httpnegotiation.Codec{testCodec{}}, n.Codecs())
}

// testCodecPtr is a codec implemented on a pointer, for a nil pointer behind the interface.
type testCodecPtr struct {
	testCodec
}

func TestNegotiatorRangeClaim(t *testing.T) {
	var got struct {
		Doc string `body:""`
	}

	claimed, err := newNegotiator(t, core()...).Bind(newRequest(t, "text/markdown", "# hi"), &got)

	require.NoError(t, err)
	assert.True(t, claimed)
	assert.Equal(t, "# hi", got.Doc)
}

func TestNegotiatorExactClaimAheadOfRange(t *testing.T) {
	var got record

	n := newNegotiator(t, httpnegotiation.Text{}, claimingCodec{name: "csv", claims: []string{"text/csv"}})

	claimed, err := n.Bind(newRequest(t, "text/csv", "a,b"), &got)

	require.NoError(t, err)
	assert.True(t, claimed)
	assert.Equal(t, "csv", got.By)
}

func TestNegotiatorBindJSON(t *testing.T) {
	var got struct {
		Name string `json:"name"`
	}

	r := newRequest(t, "application/json; charset=utf-8", `{"name":"a"}`)

	claimed, err := newNegotiator(t, core()...).Bind(r, &got)

	require.NoError(t, err)
	assert.True(t, claimed)
	assert.Equal(t, "a", got.Name)
}

func TestNegotiatorBindPluggedCodec(t *testing.T) {
	for _, contentType := range []string{"application/x-test", "application/vnd.test"} {
		t.Run(contentType, func(t *testing.T) {
			var got message

			claimed, err := newNegotiator(t, testCodec{}).Bind(newRequest(t, contentType, "test:a"), &got)

			require.NoError(t, err)
			assert.True(t, claimed)
			assert.Equal(t, "a", got.Name)
		})
	}
}

func TestNegotiatorBindLeftToTheCaller(t *testing.T) {
	for name, tt := range map[string]struct {
		codecs      []httpnegotiation.Codec
		contentType string
	}{
		"form":                  {codecs: core(), contentType: "application/x-www-form-urlencoded"},
		"unplugged":             {codecs: core(), contentType: "application/x-test"},
		"no Content-Type":       {codecs: core(), contentType: ""},
		"malformed":             {codecs: core(), contentType: "application/"},
		"JSON without the core": {contentType: "application/json"},
		"XML":                   {codecs: core(), contentType: "application/xml"},
	} {
		t.Run(name, func(t *testing.T) {
			var got struct {
				Email string `form:"email"`
			}

			r := newRequest(t, tt.contentType, "email=a%40b.c")
			n := newNegotiator(t, tt.codecs...)

			assert.False(t, n.Claims(r))

			claimed, err := n.Bind(r, &got)

			require.NoError(t, err)
			assert.False(t, claimed)

			body, err := io.ReadAll(r.Body)

			require.NoError(t, err)
			assert.Equal(t, "email=a%40b.c", string(body))
		})
	}
}

func TestNegotiatorBindNoBody(t *testing.T) {
	got := struct {
		Name string `json:"name"`
	}{Name: "kept"}

	r := newRequest(t, "application/json", "")
	r.ContentLength = 0

	claimed, err := newNegotiator(t, core()...).Bind(r, &got)

	require.NoError(t, err)
	assert.False(t, claimed)
	assert.Equal(t, "kept", got.Name)
}

func TestNegotiatorBindUnsupportedTarget(t *testing.T) {
	var got struct {
		Name string
	}

	r := newRequest(t, "application/x-test", "test:a")
	n := newNegotiator(t, append(core(), testCodec{})...)

	assert.True(t, n.Claims(r))

	claimed, err := n.Bind(r, &got)

	require.ErrorIs(t, err, httpnegotiation.ErrUnsupportedMediaType)
	assert.True(t, claimed)
	assert.Equal(t, http.StatusUnsupportedMediaType, statusCode(err))
	assert.Contains(t, err.Error(), `"application/x-test"`)

	e, ok := err.(*httpnegotiation.Error) //nolint:errorlint // Bind returns the *Error itself.

	require.True(t, ok)
	assert.Equal(t, []string{"application/json"}, e.Types)
}

func TestNegotiatorBindMalformedBody(t *testing.T) {
	t.Run("JSON", func(t *testing.T) {
		var got struct {
			Name string `json:"name"`
		}

		_, err := newNegotiator(t, core()...).Bind(newRequest(t, "application/json", `{"name":`), &got)

		require.ErrorIs(t, err, httpnegotiation.ErrMalformedBody)
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
		assert.Equal(t, http.StatusBadRequest, statusCode(err))
	})

	t.Run("plugged in", func(t *testing.T) {
		var got message

		_, err := newNegotiator(t, testCodec{}).Bind(newRequest(t, "application/x-test", "nope"), &got)

		require.ErrorIs(t, err, httpnegotiation.ErrMalformedBody)
		require.ErrorIs(t, err, errBadTestBody)
		assert.Equal(t, http.StatusBadRequest, statusCode(err))
	})
}

func TestNegotiatorBindTrailingData(t *testing.T) {
	var got struct {
		Name string `json:"name"`
	}

	_, err := newNegotiator(t, core()...).Bind(newRequest(t, "application/json", `{"name":"a"}{"name":"b"}`), &got)

	require.ErrorIs(t, err, httpnegotiation.ErrMalformedBody)
	require.ErrorIs(t, err, httpnegotiation.ErrTrailingData)
	require.ErrorIs(t, err, codec.ErrTrailingData)
	assert.Equal(t, http.StatusBadRequest, statusCode(err))

	e, ok := err.(*httpnegotiation.Error) //nolint:errorlint // Bind returns the *Error itself.

	require.True(t, ok)
	assert.Equal(t, "malformed_body", e.Code())
}

func TestNegotiatorBindBodyLimitInWhitespaceTail(t *testing.T) {
	tooLarge := &statusError{code: http.StatusRequestEntityTooLarge}

	_, err := newNegotiator(t, core()...).Bind(limitedRequest(t, "{\"name\":\"a\"} \n", tooLarge), &struct {
		Name string `json:"name"`
	}{})

	require.ErrorIs(t, err, tooLarge)
	require.NotErrorIs(t, err, httpnegotiation.ErrMalformedBody)
	assert.Equal(t, http.StatusRequestEntityTooLarge, statusCode(err))
}

func TestNegotiatorBindStrayByteBeforeBodyLimit(t *testing.T) {
	tooLarge := &statusError{code: http.StatusRequestEntityTooLarge}

	_, err := newNegotiator(t, core()...).Bind(limitedRequest(t, `{"name":"a"} x`, tooLarge), &struct {
		Name string `json:"name"`
	}{})

	require.ErrorIs(t, err, httpnegotiation.ErrMalformedBody)
	require.ErrorIs(t, err, httpnegotiation.ErrTrailingData)
	assert.Equal(t, http.StatusBadRequest, statusCode(err))
}

// limitedRequest returns a JSON request of unknown length whose body reads body, then fails with limit, as a body
// limit tripped after body does.
func limitedRequest(t *testing.T, body string, limit error) *http.Request {
	t.Helper()

	r := newRequest(t, "application/json", "")
	r.Body = io.NopCloser(io.MultiReader(strings.NewReader(body), failingReader{err: limit}))
	r.ContentLength = -1

	return r
}

func TestNegotiatorBindKeepsReadErrorStatus(t *testing.T) {
	tooLarge := &statusError{code: http.StatusRequestEntityTooLarge}

	var got struct {
		Name string `json:"name"`
	}

	r := newRequest(t, "application/json", "")
	r.Body = io.NopCloser(io.MultiReader(strings.NewReader(`{"name":"a`), failingReader{err: tooLarge}))
	r.ContentLength = -1

	_, err := newNegotiator(t, core()...).Bind(r, &got)

	require.ErrorIs(t, err, tooLarge)
	require.NotErrorIs(t, err, httpnegotiation.ErrMalformedBody)
	assert.Equal(t, http.StatusRequestEntityTooLarge, statusCode(err))
}

// statusError is an error carrying a status, as Echo's body limit's is.
type statusError struct {
	code int
}

func (e *statusError) Error() string {
	return http.StatusText(e.code)
}

func (e *statusError) StatusCode() int {
	return e.code
}

func TestNegotiatorBindStandardContentTypes(t *testing.T) {
	// target has a JSON field and a body field, so the text codec can take any text/* body.
	type target struct {
		Name string `json:"name"`
		Body string `            body:""`
	}

	for _, tt := range []struct {
		contentType string
		body        string
		claimed     bool
		want        target
	}{
		{contentType: "application/json", body: `{"name":"a"}`, claimed: true, want: target{Name: "a"}},
		{contentType: "application/json; charset=utf-8", body: `{"name":"a"}`, claimed: true, want: target{Name: "a"}},
		{contentType: "Application/JSON", body: `{"name":"a"}`, claimed: true, want: target{Name: "a"}},
		{contentType: "text/plain", body: "hi", claimed: true, want: target{Body: "hi"}},
		{contentType: "text/plain; charset=iso-8859-1", body: "hi", claimed: true, want: target{Body: "hi"}},
		{contentType: "text/csv", body: "a,b", claimed: true, want: target{Body: "a,b"}},
		{contentType: "text/html", body: "<p>hi</p>", claimed: true, want: target{Body: "<p>hi</p>"}},
		{contentType: "text/markdown", body: "# hi", claimed: true, want: target{Body: "# hi"}},
		{contentType: "text/xml", body: "<a/>", claimed: true, want: target{Body: "<a/>"}},
		{contentType: "application/xml", body: "<a/>"},
		{contentType: "application/x-www-form-urlencoded", body: "name=a"},
		{contentType: "multipart/form-data; boundary=x", body: "--x--"},
		{contentType: "application/octet-stream", body: "\x00\x01"},
		{contentType: "application/problem+json", body: `{"title":"a"}`},
		{contentType: "application/merge-patch+json", body: `{"name":"a"}`},
		{contentType: "application/x-ndjson", body: `{"name":"a"}`},
		{contentType: "application/x-protobuf", body: "\x0a\x01a"},
		{contentType: "image/png", body: "\x89PNG"},
	} {
		t.Run(tt.contentType, func(t *testing.T) {
			var got target

			r := newRequest(t, tt.contentType, tt.body)
			n := newNegotiator(t, core()...)

			assert.Equal(t, tt.claimed, n.Claims(r))

			claimed, err := n.Bind(r, &got)

			require.NoError(t, err)
			assert.Equal(t, tt.claimed, claimed)
			assert.Equal(t, tt.want, got)

			if !tt.claimed {
				rest, readErr := io.ReadAll(r.Body)

				require.NoError(t, readErr)
				assert.Equal(t, tt.body, string(rest), "an unclaimed body is left unread")
			}
		})
	}
}

func TestNegotiatorZeroValue(t *testing.T) {
	var n httpnegotiation.Negotiator

	r := newRequest(t, "application/json", `{"name":"a"}`)

	assert.False(t, n.Claims(r))

	claimed, err := n.Bind(r, &struct{}{})

	require.NoError(t, err)
	assert.False(t, claimed)
	assert.Empty(t, n.Codecs())
}

func TestNegotiatorInvalidClaim(t *testing.T) {
	for name, claim := range map[string]string{
		"unparsable":      "application/",
		"with parameters": "application/json; charset=utf-8",
		"any type":        "*/*",
		"no subtype":      "json",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := httpnegotiation.NewNegotiator(
				claimingCodec{claims: []string{claim}, contentType: "application/x-a"},
			)

			require.ErrorIs(t, err, httpnegotiation.ErrInvalidMediaType)
			assert.Contains(t, err.Error(), `"`+claim+`"`)
			assert.Contains(t, err.Error(), "httpnegotiation_test.claimingCodec")
		})
	}
}
