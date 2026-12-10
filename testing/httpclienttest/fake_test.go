package httpclienttest_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/testing/httpclienttest"
)

func TestMatchMostSpecificPattern(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("api.test/users/", httpclienttest.Status(http.StatusTeapot))
	f.Handle("GET api.test/users/{id}", httpclienttest.Status(http.StatusOK))

	c := &http.Client{Transport: f.Transport(nil)}

	resp, _, err := send(t, c, http.MethodGet, "https://api.test/users/42", nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	resp, _, err = send(t, c, http.MethodDelete, "https://api.test/users/42", nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusTeapot, resp.StatusCode, "a pattern without a method matches every method")
}

func TestMatchWildcardReadByFunc(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/users/{id}", httpclienttest.Func(func(r *http.Request) httpclienttest.Answer {
		return httpclienttest.Body(http.StatusOK, "text/plain", []byte(r.PathValue("id")))
	}))

	_, body, err := send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodGet, "https://api.test/users/42", nil)
	require.NoError(t, err)
	assert.Equal(t, "42", body)
}

func TestMatchFuncReadsBody(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("POST api.test/orders", httpclienttest.Func(func(r *http.Request) httpclienttest.Answer {
		b, err := io.ReadAll(r.Body)
		require.NoError(t, err)

		return httpclienttest.Body(http.StatusCreated, "text/plain", b)
	}))

	// A reader of unknown length, so the client streams it.
	body := io.MultiReader(strings.NewReader("first "), strings.NewReader("second"))

	resp, got, err := send(
		t,
		&http.Client{Transport: f.Transport(nil)},
		http.MethodPost,
		"https://api.test/orders",
		body,
	)
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, "first second", got)
}

func TestMatchWireHost(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/users/{id}", httpclienttest.Status(http.StatusOK))

	c := &http.Client{Transport: f.Transport(nil)}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://10.0.0.1:8443/users/42", nil)
	require.NoError(t, err)

	req.Host = "api.test:8443"

	resp, err := c.Do(req)
	require.NoError(t, err)

	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode, "the Host override names the wire host")

	resp, _, err = send(t, c, http.MethodGet, "https://api.test:8443/users/42", nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode, "the port takes no part in matching")
}

func TestMatchHEADByGETPattern(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/users/{id}",
		httpclienttest.Body(http.StatusOK, "application/json", []byte(`{"id":42}`)).WithHeader("X-Id", "42"))

	resp, body, err := send(
		t,
		&http.Client{Transport: f.Transport(nil)},
		http.MethodHead,
		"https://api.test/users/42",
		nil,
	)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "application/json", resp.Header.Get("Content-Type"))
	assert.Equal(t, "42", resp.Header.Get("X-Id"))
	assert.Empty(t, body)
}

func TestMatchIgnoresQuery(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/users/{id}", httpclienttest.Status(http.StatusOK))

	resp, _, err := send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodGet,
		"https://api.test/users/42?expand=true", nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestPatternConflictFails(t *testing.T) {
	msg := expectFailure(t, func(tb testing.TB) {
		f := httpclienttest.New(tb)
		f.Handle("GET api.test/users/{id}", httpclienttest.Status(http.StatusOK))
		f.Handle("GET api.test/users/{name}", httpclienttest.Status(http.StatusOK))
	})

	assert.Contains(t, msg, `"GET api.test/users/{name}"`)
}

func TestPatternInvalidFails(t *testing.T) {
	msg := expectFailure(t, func(tb testing.TB) {
		httpclienttest.New(tb).AllowStray("GET api.test/{")
	})

	assert.Contains(t, msg, `"GET api.test/{"`)
}

func TestStrayUnmatched(t *testing.T) {
	var err error

	msg := expectFailure(t, func(tb testing.TB) {
		f := httpclienttest.New(tb)
		f.Handle("GET api.test/orders", httpclienttest.Status(http.StatusOK))

		_, _, err = send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodPost, "https://api.test/orders",
			strings.NewReader("{}"))
	})

	assert.Contains(t, msg, "POST https://api.test/orders")
	require.ErrorIs(t, err, httpclienttest.ErrNotFaked)
}

func TestStraySwallowedStillFails(t *testing.T) {
	expectFailure(t, func(tb testing.TB) {
		f := httpclienttest.New(tb)

		// The code under test logs and drops the error.
		_, _, _ = send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodGet, "https://api.test/ping", nil)
	})
}

func TestStrayRedirectPath(t *testing.T) {
	var err error

	expectFailure(t, func(tb testing.TB) {
		f := httpclienttest.New(tb)
		f.Handle("GET api.test/users/", httpclienttest.Status(http.StatusOK))

		_, _, err = send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodGet, "https://api.test/users", nil)
	})

	require.ErrorIs(t, err, httpclienttest.ErrNotFaked)
}

func TestStrayAllowedReachesTransport(t *testing.T) {
	var got string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		assert.NoError(t, err)

		got = string(b)

		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	f := httpclienttest.New(t)
	f.AllowStray("127.0.0.1/")

	body := io.MultiReader(strings.NewReader("whole "), strings.NewReader("body"))

	resp, _, err := send(t, &http.Client{Transport: f.Transport(http.DefaultTransport)}, http.MethodPost,
		srv.URL+"/hooks", body)
	require.NoError(t, err)
	assert.Equal(t, http.StatusAccepted, resp.StatusCode)
	assert.Equal(t, "whole body", got)

	records := f.Matched("127.0.0.1/")
	require.Len(t, records, 1)
	assert.Equal(t, "whole body", string(records[0].Body))
}

func TestStrayAllowedWithoutTransport(t *testing.T) {
	var err error

	expectFailure(t, func(tb testing.TB) {
		f := httpclienttest.New(tb)
		f.AllowStray("127.0.0.1/")

		_, _, err = send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodGet, "http://127.0.0.1:1/", nil)
	})

	require.ErrorIs(t, err, httpclienttest.ErrNotFaked)
}

// idleCloser is a round tripper that counts CloseIdleConnections calls.
type idleCloser struct {
	http.RoundTripper

	closed int
}

func (c *idleCloser) CloseIdleConnections() {
	c.closed++
}

func TestTransportClosesIdleConnections(t *testing.T) {
	next := &idleCloser{RoundTripper: http.DefaultTransport}

	(&http.Client{Transport: httpclienttest.New(t).Transport(next)}).CloseIdleConnections()

	assert.Equal(t, 1, next.closed)
}

func TestMatchBareHostAsRoot(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/{$}", httpclienttest.Status(http.StatusNoContent))

	resp, _, err := send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodGet, "https://api.test", nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)

	records := f.Matched("GET api.test/{$}")
	require.Len(t, records, 1)
	assert.Equal(t, "https://api.test", records[0].URL.String(), "the record keeps the URL as sent")
}

func TestPatternNilAnswerFails(t *testing.T) {
	msg := expectFailure(t, func(tb testing.TB) {
		httpclienttest.New(tb).Handle("GET api.test/users/{id}", nil)
	})

	assert.Contains(t, msg, `"GET api.test/users/{id}"`)
	assert.Contains(t, msg, "nil answer")
}

func TestPatternWithPortFails(t *testing.T) {
	for _, pattern := range []string{"GET api.test:8443/users", "127.0.0.1:54321/"} {
		t.Run(pattern, func(t *testing.T) {
			msg := expectFailure(t, func(tb testing.TB) {
				f := httpclienttest.New(tb)
				f.Handle(pattern, httpclienttest.Status(http.StatusOK))
				f.AllowStray(pattern)
			})

			assert.Contains(t, msg, strconv.Quote(pattern))
			assert.Contains(t, msg, "without their port")
		})
	}
}

func TestStrayWithoutSchemeOrHost(t *testing.T) {
	var (
		err     error
		records []httpclienttest.Record
	)

	msg := expectFailure(t, func(tb testing.TB) {
		f := httpclienttest.New(tb)
		f.Handle("GET /users", httpclienttest.Status(http.StatusOK))

		_, _, err = send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodGet, "/users", nil)
		records = f.Requests()
	})

	require.ErrorIs(t, err, httpclienttest.ErrNotFaked)
	assert.Contains(t, msg, "GET /users")
	assert.Contains(t, msg, "lacks an http or https scheme or a host")
	require.Len(t, records, 1)
	assert.Empty(t, records[0].Pattern)
}

func TestMatchEmptyMethodAsGET(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/users", httpclienttest.Status(http.StatusOK))

	u, err := url.Parse("https://api.test/users")
	require.NoError(t, err)

	req := (&http.Request{URL: u, Header: http.Header{}}).WithContext(t.Context())

	resp, err := (&http.Client{Transport: f.Transport(nil)}).Do(req)
	require.NoError(t, err)

	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Empty(t, req.Method, "the client's request is left unchanged")

	records := f.Matched("GET api.test/users")
	require.Len(t, records, 1)
	assert.Equal(t, http.MethodGet, records[0].Method)
}
