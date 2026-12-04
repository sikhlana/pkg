package httpproblem_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sikhlana/pkg/http/httpproblem"
)

// traceExtractor returns trace_id, as an extractor reading the request's span would.
func traceExtractor(context.Context) map[string]any {
	return map[string]any{"trace_id": "from-extractor"}
}

func TestWriterWriteError(t *testing.T) {
	rec := httptest.NewRecorder()

	var w httpproblem.Writer

	w.WriteError(rec, request(t, "/orders/123"), withStatus(http.StatusNotFound, errBase))

	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
	assert.JSONEq(t,
		`{"type":"about:blank","code":"not_found","title":"Not Found","status":404,"instance":"/orders/123"}`,
		rec.Body.String(),
	)
}

func TestWriterPlainError(t *testing.T) {
	rec := httptest.NewRecorder()

	httpproblem.NewWriter().WriteError(rec, request(t, "/"), errBase)

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.NotContains(t, rec.Body.String(), errBase.Error())
	assert.NotContains(t, decode(t, rec.Body.Bytes()), "detail")
}

func TestWriterZeroStatus(t *testing.T) {
	rec := httptest.NewRecorder()

	assert.NotPanics(t, func() {
		httpproblem.NewWriter().WriteError(rec, request(t, "/"), withStatus(0, errBase))
	})

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, "internal_server_error", decode(t, rec.Body.Bytes())["code"])
}

func TestWriterExtensions(t *testing.T) {
	t.Run("an error's members", func(t *testing.T) {
		rec := httptest.NewRecorder()
		err := withStatus(http.StatusBadRequest, withExtensions(map[string]any{
			"errors": []any{map[string]any{"field": "name", "message": "is required"}},
		}, errBase))

		httpproblem.NewWriter().WriteError(rec, request(t, "/"), err)

		members := decode(t, rec.Body.Bytes())

		assert.Equal(t, []any{map[string]any{"field": "name", "message": "is required"}}, members["errors"])
		assert.InDelta(t, http.StatusBadRequest, members["status"], 0)
	})

	t.Run("an extractor's members", func(t *testing.T) {
		rec := httptest.NewRecorder()

		httpproblem.NewWriter(traceExtractor).WriteError(rec, request(t, "/"), errBase)

		assert.Equal(t, "from-extractor", decode(t, rec.Body.Bytes())["trace_id"])
	})

	t.Run("the error wins", func(t *testing.T) {
		rec := httptest.NewRecorder()
		err := withExtensions(map[string]any{"trace_id": "from-error"}, errBase)

		httpproblem.NewWriter(traceExtractor).WriteError(rec, request(t, "/"), err)

		assert.Equal(t, "from-error", decode(t, rec.Body.Bytes())["trace_id"])
	})

	t.Run("a defined member can't be replaced", func(t *testing.T) {
		rec := httptest.NewRecorder()
		err := withStatus(http.StatusNotFound, withExtensions(map[string]any{"status": 200}, errBase))

		httpproblem.NewWriter().WriteError(rec, request(t, "/"), err)

		assert.Equal(t, http.StatusNotFound, rec.Code)
		assert.Equal(t, 1, strings.Count(rec.Body.String(), `"status"`))
		assert.Contains(t, rec.Body.String(), `"status":404`)
	})
}

func TestWriterUnencodable(t *testing.T) {
	rec := httptest.NewRecorder()
	err := withStatus(http.StatusBadRequest, withExtensions(map[string]any{"ch": make(chan int)}, errBase))

	httpproblem.NewWriter(traceExtractor).WriteError(rec, request(t, "/orders"), err)

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
	assert.JSONEq(t,
		`{"type":"about:blank","code":"bad_request","title":"Bad Request","status":400,"instance":"/orders"}`,
		rec.Body.String(),
	)
}

func TestWriterClearsHeaders(t *testing.T) {
	t.Run("a failed download", func(t *testing.T) {
		rec := httptest.NewRecorder()

		rec.Header().Set("Content-Disposition", `attachment; filename="report.csv"`)
		rec.Header().Set("Content-Length", "2048")
		rec.Header().Set("Content-Encoding", "gzip")

		httpproblem.NewWriter().
			WriteError(rec, request(t, "/report.csv"), withStatus(http.StatusInternalServerError, errBase))

		assert.Empty(t, rec.Header().Values("Content-Disposition"))
		assert.Empty(t, rec.Header().Values("Content-Length"))
		assert.Empty(t, rec.Header().Values("Content-Encoding"))
		assert.InDelta(t, http.StatusInternalServerError, decode(t, rec.Body.Bytes())["status"], 0)
	})

	t.Run("other headers kept", func(t *testing.T) {
		rec := httptest.NewRecorder()

		rec.Header().Set("Cache-Control", "no-store")

		httpproblem.NewWriter().WriteError(rec, request(t, "/"), withStatus(http.StatusNotFound, errBase))

		assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	})
}

func TestWriterOutsideRouter(t *testing.T) {
	var w httpproblem.Writer

	auth := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") == "" {
				w.WriteError(rw, r, withStatus(http.StatusUnauthorized, errBase))

				return
			}

			next.ServeHTTP(rw, r)
		})
	}

	handler := auth(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		rw.WriteHeader(http.StatusNoContent)
	}))

	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, request(t, "/files/My%20Doc"))

	members := decode(t, rec.Body.Bytes())

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, "unauthorized", members["code"])
	assert.Equal(t, "/files/My%20Doc", members["instance"])
}
