package codec_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"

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

func TestJSONTrailingData(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "second value", body: `{"name":"a"}{"name":"b"}`},
		{name: "stray byte", body: `{"name":"a"} x`},
		{name: "stray delimiter", body: `{"name":"a"}}`},
		{name: "unterminated tail", body: `{"name":"a"} "b`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got record

			err := codec.JSON{}.Decode(strings.NewReader(tt.body), &got)
			require.ErrorIs(t, err, codec.ErrTrailingData)
		})
	}
}

func TestJSONTrailingWhitespace(t *testing.T) {
	var got record

	require.NoError(t, codec.JSON{}.Decode(strings.NewReader("{\"by\":\"a\"} \n\t\r\n"), &got))
	assert.Equal(t, "a", got.By)
}

func TestJSONEmptyBody(t *testing.T) {
	var got record

	require.ErrorIs(t, codec.JSON{}.Decode(strings.NewReader(""), &got), io.EOF)
}

func TestJSONStreamedBody(t *testing.T) {
	var got record

	require.NoError(t, codec.JSON{}.Decode(iotest.OneByteReader(strings.NewReader(`{"by":"a"}`+"\n")), &got))
	assert.Equal(t, "a", got.By)

	err := codec.JSON{}.Decode(iotest.OneByteReader(strings.NewReader(`{"by":"a"} {}`)), &got)
	require.ErrorIs(t, err, codec.ErrTrailingData)
}

func TestJSONReaderFailsAfterValue(t *testing.T) {
	tests := []struct {
		name  string
		value string
		err   error
	}{
		{name: "its own error", value: `{"by":"a"}`, err: errors.New("boom")},
		{name: "a cut body", value: `{"by":"a"}`, err: io.ErrUnexpectedEOF},
		{name: "a cut body after whitespace", value: "{\"by\":\"a\"} \n", err: io.ErrUnexpectedEOF},
		{name: "a wrapped EOF", value: `{"by":"a"}`, err: fmt.Errorf("closing: %w", io.EOF)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got record

			err := codec.JSON{}.Decode(io.MultiReader(strings.NewReader(tt.value), iotest.ErrReader(tt.err)), &got)
			require.ErrorIs(t, err, tt.err)
			assert.NotErrorIs(t, err, codec.ErrTrailingData)
		})
	}
}

func TestJSONTrailingDataHoldsOffsetNotBody(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		offset int
	}{
		{name: "stray word", body: `{"a":1} secret`, offset: 8},
		{name: "second value", body: `{"a":1}{"b":2}`, offset: 7},
		{name: "number after a space", body: `{"a":1} 2`, offset: 8},
		{name: "unterminated tail", body: `{"a":1} "secret`, offset: 8},
		{name: "number overflowing float64", body: `{"a":1} 1e999`, offset: 8},
		{name: "long string", body: "{\"a\":1}\n\t\"" + strings.Repeat("secret", 1<<20) + `"`, offset: 9},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got map[string]any

			err := codec.JSON{}.Decode(strings.NewReader(tt.body), &got)
			require.ErrorIs(t, err, codec.ErrTrailingData)
			assert.Equal(t, fmt.Sprintf("trailing data after JSON value at offset %d", tt.offset), err.Error())
		})
	}
}
