package httpclienttest_test

import (
	"context"
	"errors"
	"mime"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/testing/httpclienttest"
)

var _ httpclienttest.Answer = httpclienttest.Response{}

func TestStatusAnswer(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/limited", httpclienttest.Status(http.StatusTooManyRequests).WithHeader("Retry-After", "0"))

	resp, body, err := send(
		t,
		&http.Client{Transport: f.Transport(nil)},
		http.MethodGet,
		"https://api.test/limited",
		nil,
	)
	require.NoError(t, err)
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	assert.Equal(t, "0", resp.Header.Get("Retry-After"))
	assert.Empty(t, body)
	assert.Zero(t, resp.ContentLength)
}

func TestBodyAnswerSentAsGiven(t *testing.T) {
	f := httpclienttest.New(t, httpclienttest.WithCodecs(httpnegotiation.JSON{}))
	f.Handle("GET api.test/users/{id}",
		httpclienttest.Body(http.StatusOK, "application/json", []byte(`{"name":`)).WithHeader("X-Upstream", "a"))

	resp, body, err := send(
		t,
		&http.Client{Transport: f.Transport(nil)},
		http.MethodGet,
		"https://api.test/users/1",
		nil,
	)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "application/json", resp.Header.Get("Content-Type"))
	assert.Equal(t, "a", resp.Header.Get("X-Upstream"))
	assert.Equal(t, `{"name":`, body)
	assert.Equal(t, int64(len(`{"name":`)), resp.ContentLength)
	assert.Equal(t, "https://api.test/users/1", resp.Request.URL.String(), "the response carries the client's request")
}

func TestWithHeaderCopies(t *testing.T) {
	base := httpclienttest.Status(http.StatusOK).WithHeader("X-A", "1")
	_ = base.WithHeader("X-B", "2")

	f := httpclienttest.New(t)
	f.Handle("GET api.test/a", base)

	resp, _, err := send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodGet, "https://api.test/a", nil)
	require.NoError(t, err)
	assert.Equal(t, "1", resp.Header.Get("X-A"))
	assert.Empty(t, resp.Header.Get("X-B"), "WithHeader leaves the response it's called on unchanged")
}

// TestContentLengthSetByTheAnswer checks a Content-Length the answer sets is sent, and is read as net/http's client
// reads it off the wire: as the response's length for a HEAD, and from the header alone for a 304.
func TestContentLengthSetByTheAnswer(t *testing.T) {
	const size = "1048576"

	sized := func(a httpclienttest.Response) httpclienttest.Response { return a.WithHeader("Content-Length", size) }

	for name, c := range map[string]struct {
		method string
		answer httpclienttest.Response
		header string
		length int64
	}{
		"HEAD with a status": {
			method: http.MethodHead, answer: sized(httpclienttest.Status(http.StatusOK)), header: size, length: 1 << 20,
		},
		"HEAD with a shorter body": {
			method: http.MethodHead, answer: sized(httpclienttest.Body(http.StatusOK, "", []byte("a"))), header: size,
			length: 1 << 20,
		},
		"GET not modified": {
			method: http.MethodGet, answer: sized(httpclienttest.Status(http.StatusNotModified)), header: size,
		},
		"GET with the body's own length": {
			method: http.MethodGet,
			answer: httpclienttest.Body(http.StatusOK, "", []byte("pong")).WithHeader("Content-Length", "4"),
			header: "4", length: 4,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := httpclienttest.New(t)
			f.Handle("api.test/blob", c.answer)

			resp, _, err := send(t, &http.Client{Transport: f.Transport(nil)}, c.method, "https://api.test/blob", nil)
			require.NoError(t, err)
			assert.Equal(t, c.header, resp.Header.Get("Content-Length"))
			assert.Equal(t, c.length, resp.ContentLength)
		})
	}
}

func TestContentLengthContradictingTheBodyFails(t *testing.T) {
	for name, answer := range map[string]httpclienttest.Response{
		"status": httpclienttest.Status(http.StatusOK),
		"body":   httpclienttest.Body(http.StatusOK, "", []byte("pong")),
	} {
		t.Run(name, func(t *testing.T) {
			var err error

			msg := expectFailure(t, func(tb testing.TB) {
				f := httpclienttest.New(tb)
				f.Handle("GET api.test/blob", answer.WithHeader("Content-Length", "1048576"))

				_, _, err = send(
					t,
					&http.Client{Transport: f.Transport(nil)},
					http.MethodGet,
					"https://api.test/blob",
					nil,
				)
			})

			require.ErrorIs(t, err, httpclienttest.ErrNotFaked)
			assert.Contains(t, msg, "GET https://api.test/blob")
			assert.Contains(t, msg, `Content-Length "1048576"`)
		})
	}
}

func TestFailedConnectionLooksReal(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("api.test/", httpclienttest.FailedConnection())

	_, _, err := send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodGet, "https://api.test/users", nil)
	require.ErrorIs(t, err, syscall.ECONNREFUSED)

	opErr, ok := errors.AsType[*net.OpError](err)
	require.True(t, ok, "the error should be a *net.OpError: %v", err)
	assert.Equal(t, "dial", opErr.Op)

	netErr, ok := errors.AsType[net.Error](err)
	require.True(t, ok)
	assert.False(t, netErr.Timeout())
}

func TestDelayEndsWithClientTimeout(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/slow", httpclienttest.Delay(time.Second, httpclienttest.Status(http.StatusOK)))

	start := time.Now()

	_, _, err := send(t, &http.Client{Transport: f.Transport(nil), Timeout: 50 * time.Millisecond}, http.MethodGet,
		"https://api.test/slow", nil)
	require.Error(t, err)
	assert.Less(t, time.Since(start), 500*time.Millisecond)

	urlErr, ok := errors.AsType[*url.Error](err)
	require.True(t, ok)
	assert.True(t, urlErr.Timeout(), "the client reports its own timeout: %v", err)
}

func TestDelayEndsWithCallerContext(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/slow", httpclienttest.Delay(time.Second, httpclienttest.Status(http.StatusOK)))

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.test/slow", nil)
	require.NoError(t, err)

	resp, err := (&http.Client{Transport: f.Transport(nil)}).Do(req)

	if resp != nil {
		_ = resp.Body.Close()
	}

	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestDelayAnswersAfterDelay(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/slow", httpclienttest.Delay(10*time.Millisecond, httpclienttest.Status(http.StatusAccepted)))

	start := time.Now()

	resp, _, err := send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodGet, "https://api.test/slow", nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusAccepted, resp.StatusCode)
	assert.GreaterOrEqual(t, time.Since(start), 10*time.Millisecond)
}

func TestSequenceAnswersInTurn(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/poll", httpclienttest.Sequence(
		httpclienttest.Status(http.StatusAccepted),
		httpclienttest.Status(http.StatusAccepted),
		httpclienttest.Status(http.StatusOK),
	))

	c := &http.Client{Transport: f.Transport(nil)}

	var codes []int

	for range 3 {
		resp, _, err := send(t, c, http.MethodGet, "https://api.test/poll", nil)
		require.NoError(t, err)

		codes = append(codes, resp.StatusCode)
	}

	assert.Equal(t, []int{http.StatusAccepted, http.StatusAccepted, http.StatusOK}, codes)
}

func TestValueAcceptPicksCodec(t *testing.T) {
	f := httpclienttest.New(t, httpclienttest.WithCodecs(httpnegotiation.JSON{}, testCodec{}))
	f.Handle("GET api.test/note", httpclienttest.Value(http.StatusOK, note{Text: "hi"}))

	resp, body, err := send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodGet, "https://api.test/note", nil,
		"Accept", testType)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, testType, resp.Header.Get("Content-Type"))
	assert.Equal(t, "note:hi", body)
}

func TestValueWithoutAcceptUsesFirstCodec(t *testing.T) {
	// The test codec placed after JSON's order of 100, so JSON comes first.
	f := httpclienttest.New(
		t,
		httpclienttest.WithCodecs(httpnegotiation.JSON{}, httpnegotiation.Ordered(200, testCodec{})),
	)
	f.Handle("GET api.test/note", httpclienttest.Value(http.StatusCreated, note{Text: "hi"}))

	resp, body, err := send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodGet, "https://api.test/note", nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, resp.StatusCode)

	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	require.NoError(t, err)
	assert.Equal(t, "application/json", mediaType)
	assert.JSONEq(t, `{"text":"hi"}`, body)
}

func TestValueNotAcceptableFails(t *testing.T) {
	var err error

	msg := expectFailure(t, func(tb testing.TB) {
		f := httpclienttest.New(tb, httpclienttest.WithCodecs(httpnegotiation.JSON{}))
		f.Handle("GET api.test/note", httpclienttest.Value(http.StatusOK, note{Text: "hi"}))

		_, _, err = send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodGet, "https://api.test/note", nil,
			"Accept", testType)
	})

	assert.Contains(t, msg, testType)
	assert.Contains(t, msg, "application/json")
	require.ErrorIs(t, err, httpnegotiation.ErrNotAcceptable)
}

func TestValueWithoutCodecsFails(t *testing.T) {
	var err error

	expectFailure(t, func(tb testing.TB) {
		f := httpclienttest.New(tb)
		f.Handle("GET api.test/note", httpclienttest.Value(http.StatusOK, note{Text: "hi"}))

		_, _, err = send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodGet, "https://api.test/note", nil)
	})

	require.ErrorIs(t, err, httpnegotiation.ErrNoCodec)
}

func TestBodyAnswerWithoutContentType(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/ping", httpclienttest.Body(http.StatusOK, "", []byte("pong")))

	resp, body, err := send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodGet, "https://api.test/ping", nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "pong", body)
}

func TestNilAnswerAtAnswerTimeFails(t *testing.T) {
	tests := []struct {
		name   string
		answer httpclienttest.Answer
		where  string
	}{
		{
			name:   "func picks nil",
			answer: httpclienttest.Func(func(*http.Request) httpclienttest.Answer { return nil }),
			where:  "the Func's pick returned no answer",
		},
		{
			name:   "func without a pick",
			answer: httpclienttest.Func(nil),
			where:  "the Func has no pick function",
		},
		{
			name:   "sequence holds nil",
			answer: httpclienttest.Sequence(nil),
			where:  "the Sequence's answer 1 is nil",
		},
		{
			name:   "delay of nil",
			answer: httpclienttest.Delay(time.Millisecond, nil),
			where:  "the Delay's answer is nil",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var err error

			msg := expectFailure(t, func(tb testing.TB) {
				f := httpclienttest.New(tb)
				f.Handle("GET api.test/x", tt.answer)

				_, _, err = send(
					t,
					&http.Client{Transport: f.Transport(nil)},
					http.MethodGet,
					"https://api.test/x",
					nil,
				)
			})

			require.ErrorIs(t, err, httpclienttest.ErrNotFaked)
			assert.Contains(t, msg, "GET https://api.test/x")
			assert.Contains(t, msg, `"GET api.test/x"`)
			assert.Contains(t, msg, tt.where)
		})
	}
}

func TestCancelledContextGetsItsError(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/users", httpclienttest.Status(http.StatusOK))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.test/users", nil)
	require.NoError(t, err)

	resp, err := (&http.Client{Transport: f.Transport(nil)}).Do(req)

	if resp != nil {
		_ = resp.Body.Close()
	}

	require.ErrorIs(t, err, context.Canceled)
	assert.Len(t, f.Matched("GET api.test/users"), 1, "the request is still recorded")
}
