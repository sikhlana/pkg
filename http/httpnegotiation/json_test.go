package httpnegotiation_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpnegotiation"
)

var _ httpnegotiation.Codec = httpnegotiation.JSON{}

func TestJSONRoundTrip(t *testing.T) {
	type order struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}

	var buf bytes.Buffer

	require.NoError(t, httpnegotiation.JSON{}.Encode(&buf, order{ID: 7, Name: "a"}))
	assert.JSONEq(t, `{"id":7,"name":"a"}`, buf.String())

	var got order

	require.NoError(t, httpnegotiation.JSON{}.Decode(&buf, &got))
	assert.Equal(t, order{ID: 7, Name: "a"}, got)
	assert.Equal(t, []string{"application/json"}, httpnegotiation.JSON{}.MediaTypes())
	assert.True(t, httpnegotiation.JSON{}.Supports(got))
}

func TestJSONMarshalerMethods(t *testing.T) {
	var buf bytes.Buffer

	require.NoError(t, httpnegotiation.JSON{}.Encode(&buf, &message{Name: "a"}))
	assert.JSONEq(t, `{"messageName":"a"}`, buf.String())

	var got message

	require.NoError(t, httpnegotiation.JSON{}.Decode(&buf, &got))
	assert.Equal(t, "a", got.Name)
}
