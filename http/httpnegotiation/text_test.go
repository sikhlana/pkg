package httpnegotiation_test

import (
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpnegotiation"
)

func TestTextBodyField(t *testing.T) {
	t.Run("string", func(t *testing.T) {
		var got struct {
			CSV string `body:""`
		}

		claimed, err := newNegotiator(t).Bind(newRequest(t, "text/csv", "a,b"), &got)

		require.NoError(t, err)
		assert.True(t, claimed)
		assert.Equal(t, "a,b", got.CSV)
	})

	t.Run("bytes", func(t *testing.T) {
		var got struct {
			Text []byte `body:""`
		}

		claimed, err := newNegotiator(t).Bind(newRequest(t, "text/plain; charset=utf-8", "hi"), &got)

		require.NoError(t, err)
		assert.True(t, claimed)
		assert.Equal(t, []byte("hi"), got.Text)
	})

	t.Run("stream", func(t *testing.T) {
		var got struct {
			Body io.ReadCloser `body:""`
		}

		claimed, err := newNegotiator(t).Bind(newRequest(t, "text/plain", "streamed"), &got)

		require.NoError(t, err)
		assert.True(t, claimed)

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
			n := newNegotiator(t)

			assert.False(t, n.Claims(r, target))

			claimed, err := n.Bind(r, target)

			require.NoError(t, err)
			assert.False(t, claimed)

			b, err := io.ReadAll(r.Body)

			require.NoError(t, err)
			assert.Equal(t, "<order><name>a</name></order>", string(b))
		})
	}
}

func TestTextClaimedExactlyByCodec(t *testing.T) {
	var got struct {
		CSV string `body:""`
	}

	r := newRequest(t, "text/csv", "a,b")

	claimed, err := newNegotiator(t, claimingCodec{"text/csv"}).Bind(r, &got)

	require.NoError(t, err)
	assert.True(t, claimed)
	assert.Empty(t, got.CSV)
}

func TestTextReadFailure(t *testing.T) {
	var got struct {
		CSV string `body:""`
	}

	r := newRequest(t, "text/csv", "")
	r.Body = io.NopCloser(failingReader{err: io.ErrUnexpectedEOF})
	r.ContentLength = -1

	_, err := newNegotiator(t).Bind(r, &got)

	require.ErrorIs(t, err, httpnegotiation.ErrMalformedBody)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Equal(t, http.StatusBadRequest, statusCode(err))
}
