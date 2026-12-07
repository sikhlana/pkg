package codec_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/codec"
)

var _ codec.OrderedCodec = codec.JSON{}

func TestJSONDeclares(t *testing.T) {
	c := codec.JSON{}

	assert.Equal(t, []string{"application/json"}, c.MediaTypes())
	assert.Equal(t, "application/json; charset=utf-8", c.ContentType())
	assert.Equal(t, 100, c.Order())
	assert.True(t, c.CanDecode(&struct{}{}))
	assert.True(t, c.CanEncode(map[string]int{}))
}

func TestJSONRoundTrip(t *testing.T) {
	type order struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}

	var buf bytes.Buffer

	require.NoError(t, codec.JSON{}.Encode(&buf, order{ID: 7, Name: "a"}))
	assert.JSONEq(t, `{"id":7,"name":"a"}`, buf.String())

	var got order

	require.NoError(t, codec.JSON{}.Decode(&buf, &got))
	assert.Equal(t, order{ID: 7, Name: "a"}, got)
}

func TestJSONMergesIntoSetFields(t *testing.T) {
	got := struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}{ID: 7}

	require.NoError(t, codec.JSON{}.Decode(strings.NewReader(`{"name":"a"}`), &got))
	assert.Equal(t, 7, got.ID)
	assert.Equal(t, "a", got.Name)
}

func TestJSONMarshalerMethods(t *testing.T) {
	var buf bytes.Buffer

	require.NoError(t, codec.JSON{}.Encode(&buf, &message{Name: "a"}))
	assert.JSONEq(t, `{"messageName":"a"}`, buf.String())

	var got message

	require.NoError(t, codec.JSON{}.Decode(&buf, &got))
	assert.Equal(t, "a", got.Name)
}
