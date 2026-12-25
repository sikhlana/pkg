package httprestclient_test

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"resty.dev/v3"
)

// freeAddr returns a loopback address nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	addr := l.Addr().String()
	require.NoError(t, l.Close())

	return addr
}

func TestProviderRetriesARefusedConnection(t *testing.T) {
	t.Parallel()

	addr := freeAddr(t)
	b := newBackend(t, http.StatusOK)

	_, err := build(t, fast("http://"+addr, 0)).R().SetContext(t.Context()).Get("/")
	require.ErrorIs(t, err, syscall.ECONNREFUSED, "without retry the attempt fails as refused")

	var hooks atomic.Int32

	// The hook runs after the refused attempt and before the next, so the second attempt finds a listener. resty hands
	// it a nil error, so the control above shows the cause.
	res, err := build(t, fast("http://"+addr, 1)).R().
		SetContext(t.Context()).
		AddRetryHooks(func(*resty.Response, error) {
			hooks.Add(1)

			l, listenErr := net.Listen("tcp", addr)
			require.NoError(t, listenErr)

			srv := &http.Server{Handler: b.srv.Config.Handler, ReadHeaderTimeout: time.Second}

			go func() { _ = srv.Serve(l) }()

			t.Cleanup(func() { _ = srv.Close() })
		}).
		Get("/")
	require.NoError(t, err)

	assert.Equal(t, int32(1), hooks.Load())
	assert.Equal(t, http.StatusOK, res.StatusCode())
	assert.Equal(t, 1, b.requests())
}

func TestProviderRetriesARefusedConnectionOnlyForIdempotentMethods(t *testing.T) {
	t.Parallel()

	var hooks atomic.Int32

	_, err := build(t, fast("http://"+freeAddr(t), 2)).R().
		SetContext(t.Context()).
		AddRetryHooks(func(*resty.Response, error) { hooks.Add(1) }).
		Post("/")

	require.ErrorIs(t, err, syscall.ECONNREFUSED)
	assert.Zero(t, hooks.Load())
}

// resetFirst serves on a loopback listener: it reads the first connection's request and resets the connection, and
// answers every later request with a 200. It counts the connections it accepted.
func resetFirst(t *testing.T) (string, *atomic.Int32) {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })

	var conns atomic.Int32

	go func() {
		for {
			c, acceptErr := l.Accept()
			if acceptErr != nil {
				return
			}

			first := conns.Add(1) == 1

			go func() {
				defer c.Close()

				if _, readErr := http.ReadRequest(bufio.NewReader(c)); readErr != nil {
					return
				}

				if first {
					// A zero linger makes Close send a reset rather than a FIN.
					_ = c.(*net.TCPConn).SetLinger(0)

					return
				}

				_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
			}()
		}
	}()

	return "http://" + l.Addr().String(), &conns
}

func TestProviderRetriesAResetConnection(t *testing.T) {
	t.Parallel()

	control, _ := resetFirst(t)

	_, err := build(t, fast(control, 0)).R().SetContext(t.Context()).Get("/")
	require.ErrorIs(t, err, syscall.ECONNRESET, "without retry the attempt fails as reset")

	base, conns := resetFirst(t)

	res, err := build(t, fast(base, 1)).R().SetContext(t.Context()).Get("/")
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, res.StatusCode())
	assert.Equal(t, int32(2), conns.Load())
}

func TestProviderDoesNotRetryATimeoutReadingTheBody(t *testing.T) {
	t.Parallel()

	var requests atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()

		select {
		case <-time.After(10 * time.Second):
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)

	// Long enough that the headers, over a real local call, arrive within it on a busy machine.
	spec := fast(srv.URL, 1)
	spec.Timeout = time.Second

	var out map[string]any

	_, err := build(t, spec).R().SetContext(t.Context()).SetResult(&out).Get("/")

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Equal(t, int32(1), requests.Load(), "the headers arrived, so the attempt isn't retried")
}
