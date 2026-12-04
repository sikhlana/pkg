package httpnegotiation_test

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpnegotiation"
)

var _ httpnegotiation.OrderedCodec = httpnegotiation.Text{}

func TestTextBodyField(t *testing.T) {
	t.Run("string", func(t *testing.T) {
		var got struct {
			CSV string `body:""`
		}

		claimed, err := newNegotiator(t, core()...).Bind(newRequest(t, "text/csv", "a,b"), &got)

		require.NoError(t, err)
		assert.True(t, claimed)
		assert.Equal(t, "a,b", got.CSV)
	})

	t.Run("bytes", func(t *testing.T) {
		var got struct {
			Text []byte `body:""`
		}

		claimed, err := newNegotiator(t, core()...).Bind(newRequest(t, "text/plain; charset=utf-8", "hi"), &got)

		require.NoError(t, err)
		assert.True(t, claimed)
		assert.Equal(t, []byte("hi"), got.Text)
	})

	t.Run("stream", func(t *testing.T) {
		var got struct {
			Body io.ReadCloser `body:""`
		}

		r := newRequest(t, "text/plain", "streamed")

		claimed, err := newNegotiator(t, core()...).Bind(r, &got)

		require.NoError(t, err)
		assert.True(t, claimed)
		assert.Equal(t, r.Body, got.Body, "the field streams the request body itself")

		b, err := io.ReadAll(got.Body)

		require.NoError(t, err)
		assert.Equal(t, "streamed", string(b))
	})
}

func TestTextWithoutBodyField(t *testing.T) {
	for name, target := range map[string]any{
		"no body field": &struct {
			Name string `xml:"name"`
		}{},
		"unexported": &struct {
			text string `body:""`
		}{},
		"unsupported type": &struct {
			N int `body:""`
		}{},
		"not a struct": new(string),
	} {
		t.Run(name, func(t *testing.T) {
			r := newRequest(t, "text/xml", "<order><name>a</name></order>")
			n := newNegotiator(t, core()...)

			assert.True(t, n.Claims(r))

			claimed, err := n.Bind(r, target)

			require.ErrorIs(t, err, httpnegotiation.ErrUnsupportedMediaType)
			assert.True(t, claimed)

			b, err := io.ReadAll(r.Body)

			require.NoError(t, err)
			assert.Equal(t, "<order><name>a</name></order>", string(b), "a declined body is left unread")
		})
	}
}

func TestTextReadFailure(t *testing.T) {
	var got struct {
		CSV string `body:""`
	}

	r := newRequest(t, "text/csv", "")
	r.Body = io.NopCloser(failingReader{err: io.ErrUnexpectedEOF})
	r.ContentLength = -1

	_, err := newNegotiator(t, core()...).Bind(r, &got)

	require.ErrorIs(t, err, httpnegotiation.ErrMalformedBody)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Equal(t, http.StatusBadRequest, statusCode(err))
}

func TestTextDeclares(t *testing.T) {
	c := httpnegotiation.Text{}

	assert.Equal(t, []string{"text/*"}, c.MediaTypes())
	assert.Empty(t, c.ContentType())
	assert.Equal(t, 100, c.Order())
	assert.False(t, c.CanEncode("hi"))
	require.ErrorIs(t, c.Encode(&bytes.Buffer{}, "hi"), errors.ErrUnsupported)
}

func TestTextStreamsPlainReader(t *testing.T) {
	var got struct {
		Body io.ReadCloser `body:""`
	}

	require.NoError(t, httpnegotiation.Text{}.Decode(strings.NewReader("hi"), &got))

	b, err := io.ReadAll(got.Body)

	require.NoError(t, err)
	assert.Equal(t, "hi", string(b))
	require.NoError(t, got.Body.Close())
}
