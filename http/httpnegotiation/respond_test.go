package httpnegotiation_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpnegotiation"
)

// respond answers an exchange with the given Accept through n, returning the error and the recorder.
func respond(
	t *testing.T,
	n *httpnegotiation.Negotiator,
	accept string,
	code int,
	v any,
) (*httptest.ResponseRecorder, error) {
	t.Helper()

	x, rec := newExchange(t, accept)
	x.r = x.r.WithContext(httpnegotiation.NewContext(x.r.Context(), n))

	return rec, httpnegotiation.Respond(x, code, v)
}

func TestRespondByAccept(t *testing.T) {
	for name, accept := range map[string]string{
		"exact":                "application/x-test",
		"another claimed type": "application/vnd.test",
		"q-value":              "application/json;q=0.5, application/x-test",
		"subtype range":        "text/html, application/*;q=0.9, application/json;q=0.1",
	} {
		t.Run(name, func(t *testing.T) {
			rec, err := respond(t, newNegotiator(t, testCodec{}), accept, http.StatusCreated, &message{Name: "a"})

			require.NoError(t, err)
			assert.Equal(t, http.StatusCreated, rec.Code)
			assert.Equal(t, "application/x-test", rec.Header().Get("Content-Type"))
			assert.Equal(t, "test:a", rec.Body.String())
		})
	}
}

func TestRespondJSONByDefault(t *testing.T) {
	for name, codecs := range map[string][]httpnegotiation.Codec{
		"none":        nil,
		"test first":  {testCodec{}, claimingCodec{"application/x-a"}},
		"test last":   {claimingCodec{"application/x-a"}, testCodec{}},
		"sorting low": {claimingCodec{"application/a"}, testCodec{}},
	} {
		for _, accept := range []string{"", "*/*", "text/html,application/xhtml+xml,*/*;q=0.8"} {
			t.Run(name+"/"+accept, func(t *testing.T) {
				rec, err := respond(t, newNegotiator(t, codecs...), accept, http.StatusOK, &message{Name: "a"})

				require.NoError(t, err)
				assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
				assert.JSONEq(t, `{"messageName":"a"}`, rec.Body.String())
			})
		}
	}
}

func TestRespondOffersOnlySupportingCodecs(t *testing.T) {
	type plain struct {
		Name string `json:"name"`
	}

	rec, err := respond(
		t,
		newNegotiator(t, testCodec{}),
		"application/x-test, application/json;q=0.9",
		http.StatusOK,
		plain{Name: "a"},
	)

	require.NoError(t, err)
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	assert.JSONEq(t, `{"name":"a"}`, rec.Body.String())
}

func TestRespondNotAcceptable(t *testing.T) {
	for name, tt := range map[string]struct {
		n      *httpnegotiation.Negotiator
		accept string
		v      any
	}{
		"unsupported type":        {n: newNegotiator(t, testCodec{}), accept: "application/xml", v: &message{}},
		"codec not plugged in":    {n: newNegotiator(t), accept: "application/x-test", v: &message{}},
		"codec doesn't support v": {n: newNegotiator(t, testCodec{}), accept: "application/x-test", v: struct{}{}},
		"malformed Accept":        {n: newNegotiator(t), accept: "application/json;q=x", v: struct{}{}},
	} {
		t.Run(name, func(t *testing.T) {
			x, _ := newExchange(t, tt.accept)
			x.r = x.r.WithContext(httpnegotiation.NewContext(x.r.Context(), tt.n))
			w := &untouched{}
			x.w = w

			err := httpnegotiation.Respond(x, http.StatusOK, tt.v)

			require.ErrorIs(t, err, httpnegotiation.ErrNotAcceptable)
			assert.Equal(t, http.StatusNotAcceptable, statusCode(err))
			assert.False(t, w.written)
			assert.Empty(t, w.header)
		})
	}
}

func TestRespondEncodingFailureWritesNothing(t *testing.T) {
	x, _ := newExchange(t, "application/json")
	w := &untouched{}
	x.w = w

	err := httpnegotiation.Respond(x, http.StatusOK, map[string]any{"c": make(chan int)})

	require.Error(t, err)
	assert.False(t, w.written)
	assert.Empty(t, w.header)
}

func TestRespondBuiltInWithoutNegotiator(t *testing.T) {
	x, rec := newExchange(t, "application/json")

	require.NoError(t, httpnegotiation.Respond(x, http.StatusOK, map[string]string{"name": "a"}))
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	assert.JSONEq(t, `{"name":"a"}`, rec.Body.String())
}

func TestRespondFromPlainHandler(t *testing.T) {
	respondErr := make(chan error, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondErr <- httpnegotiation.Respond(exchange{r: r, w: w}, http.StatusOK, map[string]string{"name": "a"})
	}))
	defer srv.Close()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	require.NoError(t, err)

	req.Header.Set("Accept", "application/json")

	res, err := srv.Client().Do(req)
	require.NoError(t, err)

	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)

	require.NoError(t, err)
	assert.Equal(t, "application/json", res.Header.Get("Content-Type"))
	assert.JSONEq(t, `{"name":"a"}`, string(body))
	require.NoError(t, <-respondErr)
}

func TestNegotiatorContext(t *testing.T) {
	_, ok := httpnegotiation.FromContext(t.Context())
	assert.False(t, ok)

	_, ok = httpnegotiation.FromContext(httpnegotiation.NewContext(t.Context(), nil))
	assert.False(t, ok)

	n := newNegotiator(t)
	got, ok := httpnegotiation.FromContext(httpnegotiation.NewContext(t.Context(), n))

	assert.True(t, ok)
	assert.Same(t, n, got)
}

func TestRespondStandardAccept(t *testing.T) {
	for _, tt := range []struct {
		accept     string
		acceptable bool
	}{
		{accept: "application/json", acceptable: true},
		{accept: "application/json; charset=utf-8", acceptable: true},
		{accept: "application/json; charset=UTF-8", acceptable: true},
		{accept: "application/json; charset=iso-8859-1"},
		{accept: "application/*", acceptable: true},
		{accept: "*/*", acceptable: true},
		{accept: "text/plain, */*;q=0.1", acceptable: true},
		{accept: "application/json;q=0", acceptable: false},
		{accept: "text/plain"},
		{accept: "text/html"},
		{accept: "text/*"},
		{accept: "application/xml"},
		{accept: "text/xml"},
		{accept: "application/problem+json"},
		{accept: "application/octet-stream"},
		{accept: "application/x-protobuf"},
		{accept: "image/png"},
	} {
		t.Run(tt.accept, func(t *testing.T) {
			rec, err := respond(t, newNegotiator(t), tt.accept, http.StatusOK, map[string]string{"name": "a"})

			if !tt.acceptable {
				require.ErrorIs(t, err, httpnegotiation.ErrNotAcceptable)
				assert.Zero(t, rec.Body.Len())

				return
			}

			require.NoError(t, err)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			assert.JSONEq(t, `{"name":"a"}`, rec.Body.String())
		})
	}
}
