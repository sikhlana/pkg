package httpproblem_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/http/httpproblem"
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

var _ httpproblem.Headerer = headerError{}

// serve writes err as a problem from a plain net/http handler that first sets the given headers, as code holding the
// writer would before failing.
func serve(t *testing.T, before http.Header, err error) *httptest.ResponseRecorder {
	t.Helper()

	var w httpproblem.Writer

	handler := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		maps.Copy(rw.Header(), before)
		w.WriteError(rw, r, err)
	})

	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, request(t, "/"))

	return rec
}

// sent returns the headers rec sent with its status, the copy taken at WriteHeader, so a header set afterwards, which
// a real server wouldn't send, doesn't count.
func sent(t *testing.T, rec *httptest.ResponseRecorder) http.Header {
	t.Helper()

	res := rec.Result()

	t.Cleanup(func() { _ = res.Body.Close() })

	return res.Header
}

func TestWriterErrorHeaders(t *testing.T) {
	t.Run("a retry header", func(t *testing.T) {
		rec := serve(t, nil,
			withStatus(http.StatusServiceUnavailable, withHeader(http.Header{"Retry-After": {"30"}}, errBase)))

		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.Equal(t, []string{"30"}, sent(t, rec).Values("Retry-After"))
		assert.InDelta(t, http.StatusServiceUnavailable, decode(t, rec.Body.Bytes())["status"], 0)
	})

	t.Run("a wrapped error's headers", func(t *testing.T) {
		err := fmt.Errorf("checking token: %w",
			withHeader(http.Header{"Www-Authenticate": {"Bearer"}}, withStatus(http.StatusUnauthorized, errBase)))

		rec := serve(t, nil, err)

		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Equal(t, []string{"Bearer"}, sent(t, rec).Values("WWW-Authenticate"))
	})

	t.Run("the outer headers win", func(t *testing.T) {
		inner := withHeader(http.Header{"Retry-After": {"60"}, "X-Reason": {"upstream"}}, errBase)

		rec := serve(t, nil, withHeader(http.Header{"Retry-After": {"10"}}, inner))

		assert.Equal(t, []string{"10"}, sent(t, rec).Values("Retry-After"))
		assert.Empty(t, sent(t, rec).Values("X-Reason"))
	})

	t.Run("an error can't change the content type", func(t *testing.T) {
		rec := serve(t, nil, withHeader(http.Header{"Content-Type": {"text/html"}, "Retry-After": {"5"}}, errBase))

		assert.Equal(t, []string{"application/problem+json"}, sent(t, rec).Values("Content-Type"))
		assert.Equal(t, []string{"5"}, sent(t, rec).Values("Retry-After"))
	})

	t.Run("a lowercase content type is ignored", func(t *testing.T) {
		rec := serve(t, nil, withHeader(http.Header{"content-type": {"text/html"}}, errBase))

		assert.Equal(t, []string{"application/problem+json"}, sent(t, rec).Values("Content-Type"))
		assert.NotContains(t, sent(t, rec), "content-type")
	})

	t.Run("the writer's other headers are ignored", func(t *testing.T) {
		rec := serve(t, nil, withHeader(http.Header{
			"Content-Encoding":    {"gzip"},
			"content-length":      {"7"},
			"Content-Disposition": {"attachment"},
		}, errBase))

		assert.Empty(t, sent(t, rec).Values("Content-Encoding"))
		assert.Empty(t, sent(t, rec).Values("Content-Length"))
		assert.Empty(t, sent(t, rec).Values("Content-Disposition"))
	})

	t.Run("a header set earlier is replaced", func(t *testing.T) {
		rec := serve(t, http.Header{"Retry-After": {"120"}}, withHeader(http.Header{"retry-after": {"5"}}, errBase))

		assert.Equal(t, []string{"5"}, sent(t, rec).Values("Retry-After"))
		assert.NotContains(t, sent(t, rec), "retry-after")
	})

	t.Run("an error carrying Set-Cookie", func(t *testing.T) {
		rec := serve(t,
			http.Header{"Set-Cookie": {"_csrf=abc"}, "Vary": {"Origin"}},
			withHeader(http.Header{"Set-Cookie": {"session=; Max-Age=0"}}, errBase),
		)

		assert.Equal(t, []string{"session=; Max-Age=0"}, sent(t, rec).Values("Set-Cookie"))
		assert.Equal(t, []string{"Origin"}, sent(t, rec).Values("Vary"))
	})

	t.Run("a name with no values removes the header", func(t *testing.T) {
		rec := serve(
			t,
			http.Header{"Cache-Control": {"max-age=60"}},
			withHeader(http.Header{"Cache-Control": nil}, errBase),
		)

		assert.NotContains(t, sent(t, rec), "Cache-Control")
	})

	t.Run("the response doesn't share the error's values", func(t *testing.T) {
		carried := http.Header{"Retry-After": {"5"}}

		rec := serve(t, nil, withHeader(carried, errBase))

		// The live map, not the snapshot sent: that's the one a handler could go on changing.
		rec.Header()["Retry-After"][0] = "changed"

		assert.Equal(t, []string{"5"}, carried["Retry-After"])
	})

	t.Run("an error carrying none leaves headers as they were", func(t *testing.T) {
		rec := serve(t, http.Header{"Cache-Control": {"no-store"}, "Retry-After": {"120"}},
			withStatus(http.StatusNotFound, errBase))

		assert.Equal(t, []string{"no-store"}, sent(t, rec).Values("Cache-Control"))
		assert.Equal(t, []string{"120"}, sent(t, rec).Values("Retry-After"))
	})
}
