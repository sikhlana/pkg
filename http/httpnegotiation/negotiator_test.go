package httpnegotiation_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpnegotiation"
)

func TestNewNegotiatorDuplicateMediaType(t *testing.T) {
	for name, codecs := range map[string][]httpnegotiation.Codec{
		"built-in JSON":    {claimingCodec{"application/json"}},
		"built-in, cased":  {claimingCodec{"Application/JSON"}},
		"two plugged in":   {testCodec{}, claimingCodec{"application/vnd.test"}},
		"one codec, twice": {claimingCodec{"application/x-a", "application/x-a"}},
		"JSON plugged in":  {httpnegotiation.JSON{}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := httpnegotiation.NewNegotiator(codecs...)

			require.ErrorIs(t, err, httpnegotiation.ErrDuplicateMediaType)
			assert.Regexp(t, `"application/(json|vnd\.test|x-a)"`, err.Error())
		})
	}
}

func TestNewNegotiatorLeavesOutNil(t *testing.T) {
	n := newNegotiator(t, nil, (*testCodecPtr)(nil), claimingCodec(nil), testCodec{})

	assert.Equal(t, []httpnegotiation.Codec{testCodec{}}, n.Codecs())
}

func TestNewNegotiatorSortsCodecs(t *testing.T) {
	n := newNegotiator(t, testCodec{}, claimingCodec{"application/x-a"})

	assert.Equal(t, []httpnegotiation.Codec{claimingCodec{"application/x-a"}, testCodec{}}, n.Codecs())
}

// testCodecPtr is a codec implemented on a pointer, for a nil pointer behind the interface.
type testCodecPtr struct {
	testCodec
}

func TestBindJSON(t *testing.T) {
	var got struct {
		Name string `json:"name"`
	}

	r := newRequest(t, "application/json; charset=utf-8", `{"name":"a"}`)

	claimed, err := newNegotiator(t).Bind(r, &got)

	require.NoError(t, err)
	assert.True(t, claimed)
	assert.Equal(t, "a", got.Name)
}

func TestBindZeroNegotiator(t *testing.T) {
	var got struct {
		Name string `json:"name"`
	}

	claimed, err := (&httpnegotiation.Negotiator{}).Bind(
		newRequest(t, "application/json", `{"name":"a"}`),
		&got,
	)

	require.NoError(t, err)
	assert.True(t, claimed)
	assert.Equal(t, "a", got.Name)
}

func TestBindPluggedCodec(t *testing.T) {
	for _, contentType := range []string{"application/x-test", "application/vnd.test"} {
		t.Run(contentType, func(t *testing.T) {
			var got message

			claimed, err := newNegotiator(
				t,
				testCodec{},
			).Bind(newRequest(t, contentType, "test:a"), &got)

			require.NoError(t, err)
			assert.True(t, claimed)
			assert.Equal(t, "a", got.Name)
		})
	}
}

func TestBindLeftToTheCaller(t *testing.T) {
	for name, contentType := range map[string]string{
		"form":            "application/x-www-form-urlencoded",
		"unplugged":       "application/x-test",
		"no Content-Type": "",
		"malformed":       "application/",
	} {
		t.Run(name, func(t *testing.T) {
			var got struct {
				Email string `form:"email"`
			}

			r := newRequest(t, contentType, "email=a%40b.c")
			n := newNegotiator(t)

			assert.False(t, n.Claims(r, &got))

			claimed, err := n.Bind(r, &got)

			require.NoError(t, err)
			assert.False(t, claimed)

			body, err := io.ReadAll(r.Body)

			require.NoError(t, err)
			assert.Equal(t, "email=a%40b.c", string(body))
		})
	}
}

func TestBindNoBody(t *testing.T) {
	got := struct {
		Name string `json:"name"`
	}{Name: "kept"}

	r := newRequest(t, "application/json", "")
	r.ContentLength = 0

	claimed, err := newNegotiator(t).Bind(r, &got)

	require.NoError(t, err)
	assert.False(t, claimed)
	assert.Equal(t, "kept", got.Name)
}

func TestBindUnsupportedTarget(t *testing.T) {
	var got struct {
		Name string
	}

	r := newRequest(t, "application/x-test", "test:a")
	n := newNegotiator(t, testCodec{})

	assert.True(t, n.Claims(r, &got))

	claimed, err := n.Bind(r, &got)

	require.ErrorIs(t, err, httpnegotiation.ErrUnsupportedMediaType)
	assert.True(t, claimed)
	assert.Equal(t, http.StatusUnsupportedMediaType, statusCode(err))
	assert.Contains(t, err.Error(), `"application/x-test"`)
}

func TestBindMalformedBody(t *testing.T) {
	t.Run("JSON", func(t *testing.T) {
		var got struct {
			Name string `json:"name"`
		}

		_, err := newNegotiator(t).Bind(newRequest(t, "application/json", `{"name":`), &got)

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

func TestBindKeepsReadErrorStatus(t *testing.T) {
	tooLarge := &statusError{code: http.StatusRequestEntityTooLarge}

	var got struct {
		Name string `json:"name"`
	}

	r := newRequest(t, "application/json", "")
	r.Body = io.NopCloser(io.MultiReader(strings.NewReader(`{"name":"a`), failingReader{err: tooLarge}))
	r.ContentLength = -1

	_, err := newNegotiator(t).Bind(r, &got)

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

func TestBindStandardContentTypes(t *testing.T) {
	// target has a JSON field and a body field, so the text binder can claim any text/* body.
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
			n := newNegotiator(t)

			assert.Equal(t, tt.claimed, n.Claims(r, &got))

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
