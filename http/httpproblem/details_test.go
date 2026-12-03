package httpproblem_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpproblem"
)

func TestDetailsMarshalJSON(t *testing.T) {
	d := httpproblem.Details{
		Type:       "about:blank",
		Code:       "bad_request",
		Title:      "Bad Request",
		Status:     http.StatusBadRequest,
		Detail:     "name is required",
		Instance:   "/orders",
		Extensions: map[string]any{"b": 2, "a": 1},
	}

	first, err := json.Marshal(d)
	require.NoError(t, err)

	second, err := json.Marshal(d)
	require.NoError(t, err)

	assert.Equal(t, first, second)
	assert.JSONEq(t,
		`{"type":"about:blank","code":"bad_request","title":"Bad Request","status":400,`+
			`"detail":"name is required","instance":"/orders","a":1,"b":2}`,
		string(first),
		"members come in a fixed order",
	)
}

func TestDetailsMarshalJSONOmitsEmpty(t *testing.T) {
	b, err := json.Marshal(httpproblem.Details{Title: "Internal Server Error", Status: http.StatusInternalServerError})
	require.NoError(t, err)

	assert.JSONEq(t, `{"title":"Internal Server Error","status":500}`, string(b))
}

func TestDetailsMarshalJSONReserved(t *testing.T) {
	d := httpproblem.From(
		request(t, "/orders/123"),
		withStatus(http.StatusNotFound, withExtensions(map[string]any{"status": 200, "region": "eu"}, errBase)),
	)

	b, err := json.Marshal(d)
	require.NoError(t, err)

	assert.JSONEq(t,
		`{"type":"about:blank","code":"not_found","title":"Not Found","status":404,`+
			`"instance":"/orders/123","region":"eu"}`,
		string(b),
	)
}

func TestDetailsMarshalJSONUnencodable(t *testing.T) {
	_, err := json.Marshal(httpproblem.Details{Status: http.StatusBadRequest, Extensions: map[string]any{
		"ch": make(chan int),
	}})

	var unsupported *json.UnsupportedTypeError

	assert.ErrorAs(t, err, &unsupported)
}
