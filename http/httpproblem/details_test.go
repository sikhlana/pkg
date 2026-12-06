package httpproblem_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpproblem"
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

func TestDetailsUnmarshalJSONRoundTrip(t *testing.T) {
	want := httpproblem.Details{
		Type:       "https://example.com/problems/conflict",
		Code:       "order_conflict",
		Title:      "Conflict",
		Status:     http.StatusConflict,
		Detail:     "the order was changed",
		Instance:   "/orders/123",
		Extensions: map[string]any{"site": map[string]any{"id": "s1", "region": "eu", "shards": []any{1.0, 2.0}}},
	}

	b, err := json.Marshal(want)
	require.NoError(t, err)

	var got httpproblem.Details

	require.NoError(t, json.Unmarshal(b, &got))
	assert.Equal(t, want, got)
}

func TestDetailsUnmarshalJSONWriterOutput(t *testing.T) {
	rec := httptest.NewRecorder()
	err := withStatus(http.StatusConflict, withCode("order_conflict", withExtensions(map[string]any{
		"site": map[string]any{"id": "s1"},
	}, errBase)))

	httpproblem.NewWriter(traceExtractor).WriteError(rec, request(t, "/orders/123"), err)

	var got httpproblem.Details

	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, httpproblem.Details{
		Type:     "about:blank",
		Code:     "order_conflict",
		Title:    "Conflict",
		Status:   http.StatusConflict,
		Instance: "/orders/123",
		Extensions: map[string]any{
			"site":     map[string]any{"id": "s1"},
			"trace_id": "from-extractor",
		},
	}, got)
}

func TestDetailsUnmarshalJSONMissingMembers(t *testing.T) {
	got := httpproblem.Details{Code: "stale", Detail: "stale", Extensions: map[string]any{"stale": true}}

	require.NoError(t, json.Unmarshal([]byte(`{"title":"Not Found","status":404}`), &got))
	assert.Equal(t, httpproblem.Details{Type: "about:blank", Title: "Not Found", Status: http.StatusNotFound}, got)
	assert.Nil(t, got.Extensions)
}

func TestDetailsUnmarshalJSONNumbers(t *testing.T) {
	var got httpproblem.Details

	require.NoError(t, json.Unmarshal([]byte(`{"status":400,"retry_after":30}`), &got))
	assert.Equal(t, map[string]any{"retry_after": 30.0}, got.Extensions, "numbers decode as float64")
}

func TestDetailsUnmarshalJSONWrongType(t *testing.T) {
	var got httpproblem.Details

	require.NoError(t, json.Unmarshal(
		[]byte(
			`{"type":"https://x/out-of-credit","code":7,"title":"Out of credit","status":"403","balance":30}`,
		),
		&got,
	))
	assert.Equal(t, httpproblem.Details{
		Type:       "https://x/out-of-credit",
		Title:      "Out of credit",
		Extensions: map[string]any{"balance": 30.0},
	}, got, "a wrong-typed defined member is dropped, not moved into Extensions, and the rest decode")
}

func TestDetailsUnmarshalJSONFails(t *testing.T) {
	for name, body := range map[string]string{
		"array":  `[{"status":409}]`,
		"string": `"problem"`,
		"number": `409`,
		"bool":   `true`,
	} {
		t.Run(name, func(t *testing.T) {
			before := httpproblem.Details{Code: "kept", Status: http.StatusTeapot}
			got := before

			err := json.Unmarshal([]byte(body), &got)

			var typeErr *json.UnmarshalTypeError

			require.ErrorAs(t, err, &typeErr)
			assert.Equal(t, reflect.TypeFor[httpproblem.Details](), typeErr.Type)
			assert.Equal(t, before, got, "a failed decode leaves the problem unchanged")
		})
	}
}

func TestDetailsUnmarshalJSONFailsInStruct(t *testing.T) {
	type envelope struct {
		Data  string              `json:"data"`
		Error httpproblem.Details `json:"error"`
	}

	var got envelope

	err := json.Unmarshal([]byte(`{"data":"x","error":"boom"}`), &got)

	var typeErr *json.UnmarshalTypeError

	// encoding/json returns an Unmarshaler's error as it is, so the type names Details but Field stays empty.
	require.ErrorAs(t, err, &typeErr)
	assert.Equal(t, reflect.TypeFor[httpproblem.Details](), typeErr.Type)
	assert.Equal(t, "string", typeErr.Value)
}

func TestDetailsUnmarshalJSONNull(t *testing.T) {
	t.Run("body", func(t *testing.T) {
		before := httpproblem.Details{Code: "kept", Status: http.StatusTeapot, Extensions: map[string]any{"kept": true}}
		got := before

		require.NoError(t, json.Unmarshal([]byte(`null`), &got))
		assert.Equal(t, before, got, "null leaves the problem unchanged")
	})

	t.Run("field", func(t *testing.T) {
		type envelope struct {
			Data  string              `json:"data"`
			Error httpproblem.Details `json:"error"`
		}

		got := envelope{Error: httpproblem.Details{Code: "kept", Status: http.StatusTeapot}}

		require.NoError(t, json.Unmarshal([]byte(`{"data":"x","error":null}`), &got))
		assert.Equal(t, envelope{Data: "x", Error: httpproblem.Details{Code: "kept", Status: http.StatusTeapot}}, got)
	})
}

func TestDetailsUnmarshalJSONNullMember(t *testing.T) {
	var got httpproblem.Details

	require.NoError(t, json.Unmarshal([]byte(`{"type":null,"title":"Conflict","status":409,"detail":null}`), &got))
	assert.Equal(t, httpproblem.Details{Type: "about:blank", Title: "Conflict", Status: http.StatusConflict}, got,
		"a null defined member counts as absent, and an absent type is about:blank")
}

func TestDetailsUnmarshalJSONAnyObject(t *testing.T) {
	var got httpproblem.Details

	require.NoError(t, json.Unmarshal([]byte(`{"message":"not a problem"}`), &got))
	assert.Equal(
		t,
		httpproblem.Details{Type: "about:blank", Extensions: map[string]any{"message": "not a problem"}},
		got,
		"any object decodes, so a caller checks Status",
	)
}

func TestDetailsUnmarshalJSONAbsentType(t *testing.T) {
	encoded, err := json.Marshal(httpproblem.Details{Title: "Conflict", Status: http.StatusConflict})
	require.NoError(t, err)

	for name, body := range map[string]string{
		"absent":  `{"title":"Conflict","status":409}`,
		"null":    `{"type":null,"title":"Conflict","status":409}`,
		"number":  `{"type":42,"title":"Conflict","status":409}`,
		"empty":   `{"type":"","title":"Conflict","status":409}`,
		"encoded": string(encoded),
	} {
		t.Run(name, func(t *testing.T) {
			var got httpproblem.Details

			require.NoError(t, json.Unmarshal([]byte(body), &got))
			assert.Equal(t, "about:blank", got.Type)
		})
	}
}

func TestDetailsUnmarshalJSONStatusNumber(t *testing.T) {
	for body, want := range map[string]int{
		`{"status":409}`:    http.StatusConflict,
		`{"status":409.0}`:  http.StatusConflict,
		`{"status":4.09e2}`: http.StatusConflict,
		`{"status":-1}`:     -1,
		`{"status":409.5}`:  0,
		`{"status":1e300}`:  0,
		`{"status":"409"}`:  0,
		`{"status":true}`:   0,
		`{"status":[409]}`:  0,
	} {
		t.Run(body, func(t *testing.T) {
			var got httpproblem.Details

			require.NoError(t, json.Unmarshal([]byte(body), &got))
			assert.Equal(t, want, got.Status, "an integral number is the status; anything else is ignored")
		})
	}
}
