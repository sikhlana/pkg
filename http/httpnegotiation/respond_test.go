package httpnegotiation_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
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

// binary stands in for protobuf's binary codec: testCodec at order 10.
func binary() httpnegotiation.Codec {
	return httpnegotiation.Ordered(10, testCodec{})
}

func TestRespondByAccept(t *testing.T) {
	for name, accept := range map[string]string{
		"exact":                "application/x-test",
		"another claimed type": "application/vnd.test",
		"q-value":              "application/json;q=0.5, application/x-test",
		"subtype range":        "text/html, application/*;q=0.9, application/json;q=0.1",
	} {
		t.Run(name, func(t *testing.T) {
			n := newNegotiator(t, append(core(), testCodec{})...)

			rec, err := respond(t, n, accept, http.StatusCreated, &message{Name: "a"})

			require.NoError(t, err)
			assert.Equal(t, http.StatusCreated, rec.Code)
			assert.Equal(t, "application/x-test", rec.Header().Get("Content-Type"))
			assert.Equal(t, "test:a", rec.Body.String())
		})
	}
}

func TestRespondOpenAccept(t *testing.T) {
	n := newNegotiator(t, append(core(), binary())...)

	for _, accept := range []string{"", "*/*", "text/html,application/xhtml+xml,*/*;q=0.8"} {
		t.Run("message/"+accept, func(t *testing.T) {
			rec, err := respond(t, n, accept, http.StatusOK, &message{Name: "a"})

			require.NoError(t, err)
			assert.Equal(t, "application/x-test", rec.Header().Get("Content-Type"))
		})

		t.Run("plain struct/"+accept, func(t *testing.T) {
			rec, err := respond(t, n, accept, http.StatusOK, map[string]string{"name": "a"})

			require.NoError(t, err)
			assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
			assert.JSONEq(t, `{"name":"a"}`, rec.Body.String())
		})
	}
}

func TestRespondClientListingOrderAtEqualQ(t *testing.T) {
	n := newNegotiator(t, append(core(), binary())...)

	rec, err := respond(t, n, "application/json, application/x-test", http.StatusOK, &message{Name: "a"})

	require.NoError(t, err)
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.JSONEq(t, `{"messageName":"a"}`, rec.Body.String())
}

func TestRespondSeveralAcceptLines(t *testing.T) {
	const jsonType, testType = "application/json; charset=utf-8", "application/x-test"

	for name, tt := range map[string]struct {
		lines []string
		want  string
	}{
		"only the second acceptable": {lines: []string{"application/xml", "application/json"}, want: jsonType},
		"the second preferred":       {lines: []string{"application/json;q=0.5", "application/x-test"}, want: testType},
		"the second refused": {
			lines: []string{"*/*", "application/x-test;q=0, application/vnd.test;q=0"}, want: jsonType,
		},
		"none acceptable": {lines: []string{"application/xml", "text/html, image/png"}},
	} {
		t.Run(name, func(t *testing.T) {
			x, rec := newExchange(t, "")
			x.r = x.r.WithContext(
				httpnegotiation.NewContext(x.r.Context(), newNegotiator(t, append(core(), binary())...)),
			)

			for _, line := range tt.lines {
				x.r.Header.Add("Accept", line)
			}

			err := httpnegotiation.Respond(x, http.StatusOK, &message{Name: "a"})

			if tt.want == "" {
				var refused *httpnegotiation.Error

				require.ErrorAs(t, err, &refused)
				require.ErrorIs(t, err, httpnegotiation.ErrNotAcceptable)
				assert.Equal(t, "application/xml, text/html, image/png", refused.MediaType)
				assert.NoError(t, refused.Cause)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, rec.Header().Get("Content-Type"))
		})
	}
}

func TestRespondPlainStructBesideProtojson(t *testing.T) {
	n := newNegotiator(t, append(core(), binary(), protoLike{})...)

	t.Run("plain struct", func(t *testing.T) {
		rec, err := respond(t, n, "application/json", http.StatusOK, map[string]string{"name": "a"})

		require.NoError(t, err)
		assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
		assert.JSONEq(t, `{"name":"a"}`, rec.Body.String())
	})

	t.Run("message", func(t *testing.T) {
		rec, err := respond(t, n, "application/json", http.StatusOK, &message{Name: "a"})

		require.NoError(t, err)
		assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
		assert.JSONEq(t, `{"proto":"a"}`, rec.Body.String())
	})
}

func TestRespondAliasOffer(t *testing.T) {
	rec, err := respond(t, newNegotiator(t, testCodec{}), "application/vnd.test", http.StatusOK, &message{Name: "a"})

	require.NoError(t, err)
	assert.Equal(t, "application/x-test", rec.Header().Get("Content-Type"))
}

func TestRespondDecodeOnlyNeverOffered(t *testing.T) {
	type upload struct {
		Body string `body:""`
	}

	for _, accept := range []string{"text/plain", "text/*"} {
		t.Run(accept, func(t *testing.T) {
			_, err := respond(t, newNegotiator(t, core()...), accept, http.StatusOK, upload{Body: "hi"})

			require.ErrorIs(t, err, httpnegotiation.ErrNotAcceptable)
		})
	}
}

func TestRespondNotAcceptable(t *testing.T) {
	for name, tt := range map[string]struct {
		n      *httpnegotiation.Negotiator
		accept string
		v      any
	}{
		"unsupported type":     {n: newNegotiator(t, core()...), accept: "application/xml", v: &message{}},
		"codec not plugged in": {n: newNegotiator(t, core()...), accept: "application/x-test", v: &message{}},
		"codec can't encode v": {n: newNegotiator(t, testCodec{}), accept: "application/x-test", v: struct{}{}},
		"malformed Accept":     {n: newNegotiator(t, core()...), accept: "application/json;q=x", v: struct{}{}},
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

func TestRespondNoCodec(t *testing.T) {
	for name, n := range map[string]*httpnegotiation.Negotiator{
		"no negotiator":    nil,
		"no codecs":        newNegotiator(t),
		"decode-only only": newNegotiator(t, httpnegotiation.Text{}),
	} {
		t.Run(name, func(t *testing.T) {
			x, _ := newExchange(t, "application/json")

			if n != nil {
				x.r = x.r.WithContext(httpnegotiation.NewContext(x.r.Context(), n))
			}

			w := &untouched{}
			x.w = w

			err := httpnegotiation.Respond(x, http.StatusOK, map[string]string{"name": "a"})

			require.ErrorIs(t, err, httpnegotiation.ErrNoCodec)
			assert.Zero(t, statusCode(err))
			assert.False(t, w.written)
		})
	}
}

func TestRespondEncodingFailureWritesNothing(t *testing.T) {
	x, _ := newExchange(t, "application/json")
	x.r = x.r.WithContext(httpnegotiation.NewContext(x.r.Context(), newNegotiator(t, core()...)))
	w := &untouched{}
	x.w = w

	err := httpnegotiation.Respond(x, http.StatusOK, map[string]any{"c": make(chan int)})

	require.Error(t, err)
	assert.False(t, w.written)
	assert.Empty(t, w.header)
}

func TestRespondFromPlainHandler(t *testing.T) {
	n := newNegotiator(t, core()...)
	respondErr := make(chan error, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(httpnegotiation.NewContext(r.Context(), n))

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
	assert.Equal(t, "application/json; charset=utf-8", res.Header.Get("Content-Type"))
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
			rec, err := respond(
				t,
				newNegotiator(t, core()...),
				tt.accept,
				http.StatusOK,
				map[string]string{"name": "a"},
			)

			if !tt.acceptable {
				require.ErrorIs(t, err, httpnegotiation.ErrNotAcceptable)
				assert.Zero(t, rec.Body.Len())

				return
			}

			require.NoError(t, err)
			assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
			assert.JSONEq(t, `{"name":"a"}`, rec.Body.String())
		})
	}
}
