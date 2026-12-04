package httpnegotiation_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpnegotiation"
	"github.com/sikhlana/pkg/http/httpproblem"
)

var (
	_ httpproblem.StatusCoder = (*httpnegotiation.Error)(nil)
	_ httpproblem.Coder       = (*httpnegotiation.Error)(nil)
	_ httpproblem.Extender    = (*httpnegotiation.Error)(nil)
)

// problem renders err through httpproblem and returns the status and the decoded body.
func problem(t *testing.T, err error) (int, map[string]any) {
	t.Helper()

	rec := httptest.NewRecorder()
	httpproblem.NewWriter().WriteError(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil), err)

	var body map[string]any

	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))

	return rec.Code, body
}

func TestErrUnsupportedMediaTypeProblem(t *testing.T) {
	var got struct {
		Name string
	}

	n := newNegotiator(t, append(core(), binary())...)

	_, err := n.Bind(newRequest(t, "application/x-test", "test:a"), &got)

	require.ErrorIs(t, err, httpnegotiation.ErrUnsupportedMediaType)

	status, body := problem(t, err)

	assert.Equal(t, http.StatusUnsupportedMediaType, status)
	assert.Equal(t, "unsupported_media_type", body["code"])
	assert.Equal(t, []any{"application/json"}, body["supported"])
}

func TestErrMalformedBodyProblem(t *testing.T) {
	var got struct {
		Name string `json:"name"`
	}

	_, err := newNegotiator(t, core()...).Bind(newRequest(t, "application/json", `{"name":`), &got)

	require.ErrorIs(t, err, httpnegotiation.ErrMalformedBody)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)

	status, body := problem(t, err)

	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, "malformed_body", body["code"])
	assert.NotContains(t, body, "detail")
	assert.NotContains(t, body, "supported")

	assert.NotContains(t, fmt.Sprint(body), "EOF", "the decoder's message never reaches the problem")
}

func TestErrNotAcceptableProblem(t *testing.T) {
	x, _ := newExchange(t, "application/xml")
	x.r = x.r.WithContext(httpnegotiation.NewContext(x.r.Context(), newNegotiator(t, core()...)))
	w := &untouched{}
	x.w = w

	err := httpnegotiation.Respond(x, http.StatusOK, map[string]string{"name": "a"})

	require.ErrorIs(t, err, httpnegotiation.ErrNotAcceptable)
	assert.False(t, w.written)

	status, body := problem(t, err)

	assert.Equal(t, http.StatusNotAcceptable, status)
	assert.Equal(t, "not_acceptable", body["code"])
	assert.Equal(t, []any{"application/json; charset=utf-8"}, body["available"])
}

func TestErrNotAcceptableNothingAvailable(t *testing.T) {
	_, err := respond(t, newNegotiator(t, testCodec{}), "application/x-test", http.StatusOK, struct{}{})

	_, body := problem(t, err)

	assert.Equal(t, []any{}, body["available"])
}

func TestErrNoCodecProblem(t *testing.T) {
	status, body := problem(t, httpnegotiation.ErrNoCodec)

	assert.Equal(t, http.StatusInternalServerError, status)
	assert.Equal(t, "internal_server_error", body["code"])
}

func TestErrStatusCodes(t *testing.T) {
	cause := errors.New("cause")

	for _, tt := range []struct {
		err    error
		status int
	}{
		{err: httpnegotiation.ErrMalformedBody, status: http.StatusBadRequest},
		{err: httpnegotiation.ErrUnsupportedMediaType, status: http.StatusUnsupportedMediaType},
		{err: httpnegotiation.ErrNotAcceptable, status: http.StatusNotAcceptable},
	} {
		t.Run(tt.err.Error(), func(t *testing.T) {
			err := &httpnegotiation.Error{Err: tt.err, MediaType: "application/x-a", Cause: cause}

			require.ErrorIs(t, err, tt.err)
			require.ErrorIs(t, err, cause)
			assert.Equal(t, tt.status, err.StatusCode())
			assert.Equal(t, tt.err.Error()+`: "application/x-a": cause`, err.Error())
		})
	}
}

func TestErrNoStatus(t *testing.T) {
	assert.Zero(t, statusCode(httpnegotiation.ErrDuplicateMediaType))
	assert.Zero(t, statusCode(httpnegotiation.ErrNoCodec))
}
