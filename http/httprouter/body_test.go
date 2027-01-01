package httprouter_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configsize"
	"go.saifmahmud.name/pkg/http/httprouter"
)

// counted counts the bytes read from a request body.
type counted struct {
	io.Reader

	read int
}

func (c *counted) Read(b []byte) (int, error) {
	n, err := c.Reader.Read(b)
	c.read += n

	return n, err
}

// multipartForm returns a multipart body holding the CSRF token tok and a file of size bytes, and its Content-Type.
func multipartForm(t *testing.T, size configsize.Bytes) (string, string) {
	t.Helper()

	var buf bytes.Buffer

	mw := multipart.NewWriter(&buf)

	require.NoError(t, mw.WriteField("csrf", "tok"))

	fw, err := mw.CreateFormFile("file", "a.bin")
	require.NoError(t, err)

	_, err = fw.Write(make([]byte, size))
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	return buf.String(), mw.FormDataContentType()
}

func TestCSRFTokenInAFormStaysWithinTheBodyLimit(t *testing.T) {
	t.Parallel()

	const (
		limit      = 4 * configsize.KiB
		urlencoded = "application/x-www-form-urlencoded"
	)

	large, largeType := multipartForm(t, 2*limit)
	small, smallType := multipartForm(t, limit/2)

	for name, tt := range map[string]struct {
		lookup            string
		body, contentType string
		chunked, cookie   bool
		status, read      int
	}{
		"over the limit": {
			lookup: "form:csrf", body: large, contentType: largeType, cookie: true,
			status: http.StatusRequestEntityTooLarge,
		},
		"over the limit, without a cookie": {
			lookup: "form:csrf", body: large, contentType: largeType,
			status: http.StatusRequestEntityTooLarge,
		},
		"over the limit, chunked": {
			lookup: "form:csrf", body: large, contentType: largeType, chunked: true, cookie: true,
			status: http.StatusRequestEntityTooLarge, read: int(limit) + 1,
		},
		"over the limit, chunked, with the token in the query too": {
			lookup: "form:q", body: large, contentType: largeType, chunked: true, cookie: true,
			status: http.StatusRequestEntityTooLarge, read: int(limit) + 1,
		},
		"over the limit, chunked and urlencoded, with the token in a header too": {
			lookup: "form:csrf,header:X-Token", chunked: true, cookie: true,
			body: url.Values{"csrf": {"tok"}, "a": {strings.Repeat("a", int(limit))}}.Encode(), contentType: urlencoded,
			status: http.StatusRequestEntityTooLarge, read: int(limit) + 1,
		},
		"within the limit": {
			lookup: "form:csrf", body: small, contentType: smallType, chunked: true, cookie: true,
			status: http.StatusNoContent, read: len(small),
		},
		"within the limit, without a token": {
			lookup: "form:csrf", body: "a=b", contentType: urlencoded, chunked: true, cookie: true,
			status: http.StatusBadRequest, read: len("a=b"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			spec := plain()
			spec.BodyLimit = limit
			spec.CSRF = httprouter.CSRFSettings{Enabled: true, TokenLookup: tt.lookup}

			handled := false
			e := router(t, spec, route{method: http.MethodPost, path: "/upload", h: func(c *echo.Context) error {
				handled = true

				return c.NoContent(http.StatusNoContent)
			}})

			body := &counted{Reader: strings.NewReader(tt.body)}
			req := request(t, http.MethodPost, "/upload?q=tok", "")
			req.Header.Set(echo.HeaderContentType, tt.contentType)
			req.Header.Set("X-Token", "tok")
			req.Body = io.NopCloser(body)
			req.ContentLength = int64(len(tt.body))

			if tt.chunked {
				req.ContentLength = -1
			}

			if tt.cookie {
				req.AddCookie(&http.Cookie{Name: "_csrf", Value: "tok"})
			}

			w := do(e, req)

			assert.Equal(t, tt.status, w.Code, w.Body)
			assert.Equal(t, tt.status == http.StatusNoContent, handled)
			assert.Equal(t, tt.read, body.read)
		})
	}
}

// uploads returns the multipart temp files in dir.
func uploads(t *testing.T, dir string) []string {
	t.Helper()

	files, err := filepath.Glob(filepath.Join(dir, "multipart-*"))
	require.NoError(t, err)

	return files
}

// postFile posts a multipart form holding a file to path, on a server of its own for e, and returns the status once
// the server has finished the request, which is when net/http removes its temp files.
func postFile(t *testing.T, e *echo.Echo, path string) int {
	t.Helper()

	srv := httptest.NewServer(e)
	defer srv.Close()

	body, contentType := multipartForm(t, configsize.KiB)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+path, strings.NewReader(body))
	require.NoError(t, err)

	req.Header.Set(echo.HeaderContentType, contentType)

	resp, err := srv.Client().Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	return resp.StatusCode
}

func TestUploadedTempFilesAreRemoved(t *testing.T) {
	type key struct{}

	// As an app's own middleware ahead of routing does to put a request ID in the context.
	copies := func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			c.SetRequest(c.Request().WithContext(context.WithValue(c.Request().Context(), key{}, "a")))

			return next(c)
		}
	}

	for name, tt := range map[string]struct {
		finish func(c *echo.Context) error
		pre    []echo.MiddlewareFunc
		status int
	}{
		"a handler that succeeds": {
			finish: func(c *echo.Context) error { return c.NoContent(http.StatusNoContent) },
			status: http.StatusNoContent,
		},
		"a handler that fails": {
			finish: func(*echo.Context) error { return errors.New("boom") },
			status: http.StatusInternalServerError,
		},
		"a handler that panics": {
			finish: func(*echo.Context) error { panic("boom") },
			status: http.StatusInternalServerError,
		},
		"middleware ahead of routing that copies the request": {
			finish: func(c *echo.Context) error { return c.NoContent(http.StatusNoContent) },
			pre:    []echo.MiddlewareFunc{copies},
			status: http.StatusNoContent,
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TMPDIR", dir)

			var spilled []string

			e := router(t, plain(), route{method: http.MethodPost, path: "/upload", h: func(c *echo.Context) error {
				// A byte of memory sends any file to disk, as one over 32 MiB goes with c.FormFile and c.Bind.
				if err := c.Request().ParseMultipartForm(1); err != nil {
					return err
				}

				spilled = uploads(t, dir)

				return tt.finish(c)
			}})
			e.Pre(tt.pre...)

			require.Equal(t, tt.status, postFile(t, e, "/upload"))
			require.Len(t, spilled, 1, "the upload went to disk")
			assert.Empty(t, uploads(t, dir))
		})
	}
}

func TestUploadedTempFilesAreRemovedUnderAMount(t *testing.T) {
	for name, tt := range map[string]struct {
		finish func(w http.ResponseWriter)
		status int
	}{
		"a handler that succeeds": {
			finish: func(w http.ResponseWriter) { w.WriteHeader(http.StatusNoContent) },
			status: http.StatusNoContent,
		},
		"a handler that panics": {
			finish: func(http.ResponseWriter) { panic("boom") },
			status: http.StatusInternalServerError,
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TMPDIR", dir)

			var spilled []string

			e := router(t, plain(), httprouter.Mount("/files", http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					if err := r.ParseMultipartForm(1); err != nil {
						http.Error(w, err.Error(), http.StatusBadRequest)

						return
					}

					spilled = uploads(t, dir)

					tt.finish(w)
				},
			)))

			require.Equal(t, tt.status, postFile(t, e, "/files/upload"))
			require.Len(t, spilled, 1, "the upload went to disk")
			assert.Empty(t, uploads(t, dir))
		})
	}
}
