package httpclienttest_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpclient"
)

// testType is the media type testCodec claims.
const testType = "application/x-test"

// note is the one type testCodec encodes and decodes.
type note struct {
	Text string `json:"text"`
}

// testCodec claims application/x-test for note alone, writing it as "note:" followed by its text. It declares no
// order, so it comes before httpnegotiation's JSON at 100.
type testCodec struct{}

func (testCodec) MediaTypes() []string { return []string{testType} }

func (testCodec) ContentType() string { return testType }

func (testCodec) CanDecode(target any) bool {
	_, ok := target.(*note)

	return ok
}

func (testCodec) CanEncode(v any) bool {
	switch v.(type) {
	case note, *note:
		return true
	default:
		return false
	}
}

func (testCodec) Decode(r io.Reader, target any) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}

	text, ok := strings.CutPrefix(string(b), "note:")

	if !ok {
		return errors.New("missing note prefix")
	}

	target.(*note).Text = text

	return nil
}

func (testCodec) Encode(w io.Writer, v any) error {
	n, ok := v.(note)

	if !ok {
		n = *v.(*note)
	}

	_, err := io.WriteString(w, "note:"+n.Text)

	return err
}

// failRecorder is a testing.TB that records failures instead of failing the real test. FailNow ends the goroutine
// calling it, as the real one does, so expectFailure runs its function on a goroutine of its own.
type failRecorder struct {
	testing.TB

	mu     sync.Mutex
	msgs   []string
	failed bool
}

func (f *failRecorder) Errorf(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.failed = true
	f.msgs = append(f.msgs, fmt.Sprintf(format, args...))
}

func (f *failRecorder) FailNow() {
	f.mu.Lock()
	f.failed = true
	f.mu.Unlock()

	runtime.Goexit()
}

// expectFailure runs run against a failRecorder, requires it to fail, and returns its failure messages.
func expectFailure(t *testing.T, run func(tb testing.TB)) string {
	t.Helper()

	f := &failRecorder{TB: t}
	done := make(chan struct{})

	go func() {
		defer close(done)

		run(f)
	}()

	<-done

	f.mu.Lock()
	defer f.mu.Unlock()

	require.True(t, f.failed, "the fake should have failed the test")

	return strings.Join(f.msgs, "\n")
}

// send sends method to target through c with body, if any, and the given headers, as name and value pairs, returning
// the response and its whole body.
func send(
	t *testing.T,
	c *http.Client,
	method, target string,
	body io.Reader,
	header ...string,
) (*http.Response, string, error) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), method, target, body)
	require.NoError(t, err)

	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}

	resp, err := c.Do(req)
	if err != nil {
		return nil, "", err
	}

	defer resp.Body.Close()

	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return resp, string(b), nil
}

// resendOn503 is a client middleware that sends a request once more when it gets a 503, as a retrying client does.
func resendOn503() httpclient.Middleware {
	return httpclient.MiddlewareFunc(func(r *http.Request, next http.RoundTripper) (*http.Response, error) {
		resp, err := next.RoundTrip(r)

		if err != nil || resp.StatusCode != http.StatusServiceUnavailable {
			return resp, err
		}

		_ = resp.Body.Close()

		return next.RoundTrip(r.Clone(r.Context()))
	})
}
