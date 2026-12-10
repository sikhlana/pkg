package httpclienttest_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/testing/httpclienttest"
)

func TestRecordsInOrder(t *testing.T) {
	var records []httpclienttest.Record

	expectFailure(t, func(tb testing.TB) {
		f := httpclienttest.New(tb)
		f.Handle("POST api.test/orders", httpclienttest.Status(http.StatusCreated))

		c := &http.Client{Transport: f.Transport(nil)}

		_, _, err := send(t, c, http.MethodPost, "https://api.test/orders?dry=1", strings.NewReader(`{"id":1}`),
			"Content-Type", "application/json", "X-Trace", "abc")
		require.NoError(t, err)

		_, _, err = send(t, c, http.MethodGet, "https://api.test/stray", nil)
		require.ErrorIs(t, err, httpclienttest.ErrNotFaked)

		records = f.Requests()
	})

	require.Len(t, records, 2)

	first := records[0]
	assert.Equal(t, "POST api.test/orders", first.Pattern)
	assert.Equal(t, http.MethodPost, first.Method)
	assert.Equal(t, "https://api.test/orders?dry=1", first.URL.String())
	assert.Equal(t, "abc", first.Header.Get("X-Trace"))
	assert.JSONEq(t, `{"id":1}`, string(first.Body))

	stray := records[1]
	assert.Empty(t, stray.Pattern, "an unmatched stray has no pattern")
	assert.Equal(t, http.MethodGet, stray.Method)
	assert.Nil(t, stray.Body)
}

func TestRecordsBodyReadableAfterSending(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("PUT api.test/files/{name}", httpclienttest.Status(http.StatusNoContent))

	// An unbuffered pipe: the client consumes it as it sends.
	pr, pw := io.Pipe()

	go func() {
		_, _ = io.WriteString(pw, strings.Repeat("x", 64<<10))
		_ = pw.Close()
	}()

	_, _, err := send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodPut, "https://api.test/files/a", pr)
	require.NoError(t, err)

	records := f.Matched("PUT api.test/files/{name}")
	require.Len(t, records, 1)
	assert.Len(t, records[0].Body, 64<<10)
}

func TestRecordsConcurrentRequests(t *testing.T) {
	const n = 50

	f := httpclienttest.New(t)
	f.Handle("GET api.test/users/{id}", httpclienttest.Status(http.StatusOK))

	c := &http.Client{Transport: f.Transport(nil)}

	var wg sync.WaitGroup

	for i := range n {
		wg.Go(func() {
			_, _, err := send(t, c, http.MethodGet, fmt.Sprintf("https://api.test/users/%d", i), nil)
			assert.NoError(t, err)
		})
	}

	wg.Wait()

	assert.Len(t, f.Requests(), n)
	assert.Len(t, f.Matched("GET api.test/users/{id}"), n)
}

func TestRecordsRetriesOnceEach(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/flaky", httpclienttest.Sequence(
		httpclienttest.Status(http.StatusServiceUnavailable),
		httpclienttest.Status(http.StatusOK),
	))

	c := &http.Client{Transport: httpclient.Chain(f.Transport(nil), resendOn503())}

	resp, _, err := send(t, c, http.MethodGet, "https://api.test/flaky", nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	records := f.Matched("GET api.test/flaky")
	require.Len(t, records, 2)
	assert.Equal(t, http.MethodGet, records[0].Method)
	assert.Equal(t, http.MethodGet, records[1].Method)
}

func TestRecordsExhaustedSequenceUnderPattern(t *testing.T) {
	var (
		first, second int
		secondErr     error
		matched       []httpclienttest.Record
	)

	msg := expectFailure(t, func(tb testing.TB) {
		f := httpclienttest.New(tb)
		f.Handle("GET api.test/once", httpclienttest.Sequence(httpclienttest.Status(http.StatusOK)))

		c := &http.Client{Transport: f.Transport(nil)}

		resp, _, err := send(t, c, http.MethodGet, "https://api.test/once", nil)

		if assert.NoError(t, err) {
			first = resp.StatusCode
		}

		_, _, secondErr = send(t, c, http.MethodGet, "https://api.test/once", nil)
		if secondErr == nil {
			second = http.StatusOK
		}

		matched = f.Matched("GET api.test/once")
	})

	assert.Equal(t, http.StatusOK, first)
	assert.Zero(t, second)
	require.ErrorIs(t, secondErr, httpclienttest.ErrNotFaked)
	require.ErrorIs(t, secondErr, httpclienttest.ErrSequenceExhausted)
	assert.Contains(t, msg, "GET https://api.test/once")
	assert.Len(t, matched, 2)
}

func TestRecordDecodeJSON(t *testing.T) {
	f := httpclienttest.New(t, httpclienttest.WithCodecs(httpnegotiation.JSON{}, testCodec{}))
	f.Handle("POST api.test/notes", httpclienttest.Status(http.StatusCreated))

	_, _, err := send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodPost, "https://api.test/notes",
		strings.NewReader(`{"name":"a"}`), "Content-Type", "application/json")
	require.NoError(t, err)

	var got struct {
		Name string `json:"name"`
	}

	records := f.Matched("POST api.test/notes")
	require.Len(t, records, 1)
	records[0].Decode(t, &got)
	assert.Equal(t, "a", got.Name)
}

func TestRecordDecodeTestCodec(t *testing.T) {
	f := httpclienttest.New(t, httpclienttest.WithCodecs(httpnegotiation.JSON{}, testCodec{}))
	f.Handle("POST api.test/notes", httpclienttest.Status(http.StatusCreated))

	_, _, err := send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodPost, "https://api.test/notes",
		strings.NewReader("note:hi"), "Content-Type", testType)
	require.NoError(t, err)

	var got note

	f.Requests()[0].Decode(t, &got)
	assert.Equal(t, "hi", got.Text)
}

func TestRecordDecodeFailures(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        string
		target      func() any
		want        []string
	}{
		{
			name:        "unclaimed content type",
			contentType: "application/x-unknown",
			body:        "raw",
			target:      func() any { return new(note) },
			want:        []string{"no codec claims", "application/x-unknown", `"raw"`},
		},
		{
			name:   "missing content type",
			body:   "raw",
			target: func() any { return new(note) },
			want:   []string{"no content type", `"raw"`},
		},
		{
			name:        "empty body",
			contentType: "application/json",
			target:      func() any { return new(map[string]any) },
			want:        []string{"request had no body", "application/json"},
		},
		{
			name:        "claiming codecs can't decode into the target",
			contentType: testType,
			body:        "note:hi",
			target:      func() any { return new(map[string]any) },
			want:        []string{"unsupported media type", testType, `"note:hi"`},
		},
		{
			name:        "malformed body",
			contentType: "application/json",
			body:        `{"name":`,
			target:      func() any { return new(map[string]any) },
			want:        []string{"malformed body", "application/json", `"{\"name\":"`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := httpclienttest.New(t, httpclienttest.WithCodecs(httpnegotiation.JSON{}, testCodec{}))
			f.Handle("POST api.test/notes", httpclienttest.Status(http.StatusCreated))

			header := []string{}

			if tt.contentType != "" {
				header = append(header, "Content-Type", tt.contentType)
			}

			_, _, err := send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodPost, "https://api.test/notes",
				strings.NewReader(tt.body), header...)
			require.NoError(t, err)

			msg := expectFailure(t, func(tb testing.TB) {
				f.Requests()[0].Decode(tb, tt.target())
			})

			for _, w := range tt.want {
				assert.Contains(t, msg, w)
			}
		})
	}
}

func TestRecordDecodeWithoutCodecsFails(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("POST api.test/notes", httpclienttest.Status(http.StatusCreated))

	_, _, err := send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodPost, "https://api.test/notes",
		strings.NewReader(`{"name":"a"}`), "Content-Type", "application/json")
	require.NoError(t, err)

	msg := expectFailure(t, func(tb testing.TB) {
		f.Requests()[0].Decode(tb, new(map[string]any))
	})

	assert.Contains(t, msg, "no codec claims")
}

func TestRecordsEmptyBodyAsNil(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("POST api.test/orders", httpclienttest.Status(http.StatusCreated))

	// A reader of unknown length that yields nothing, so the client sends it rather than http.NoBody.
	_, _, err := send(t, &http.Client{Transport: f.Transport(nil)}, http.MethodPost, "https://api.test/orders",
		io.MultiReader())
	require.NoError(t, err)

	records := f.Matched("POST api.test/orders")
	require.Len(t, records, 1)
	assert.Nil(t, records[0].Body)
}
