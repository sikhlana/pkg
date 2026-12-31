package httpaccesslog_test

import (
	"bufio"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpserver"
)

// errSource is what a source that can't be read fails with.
var errSource = errors.New("upstream reset")

// failing is a source that fails before its first byte.
type failing struct{}

func (failing) Read([]byte) (int, error) {
	return 0, errSource
}

// source returns a reader of s without a WriteTo, so io.Copy hands it to the response's ReadFrom, when it has one.
func source(s string) io.Reader {
	return struct{ io.Reader }{strings.NewReader(s)}
}

// Each way a status goes out, over both protocols: over HTTP/2 a response has no ReadFrom, and a copy writes instead.
func TestTheStatusIsTheOneSent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		handler http.HandlerFunc
		status  int
		size    int
	}{
		{"set", answer(http.StatusNoContent), http.StatusNoContent, 0},
		{"set, then written", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("missing"))
		}, http.StatusNotFound, 7},
		{"written", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("po"))
			_, _ = w.Write([]byte("ng"))
		}, http.StatusOK, 4},
		{"written with no bytes, then set too late", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(nil)

			w.WriteHeader(http.StatusInternalServerError)
		}, http.StatusOK, 0},
		{"written as a string", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "pong")
		}, http.StatusOK, 4},
		{"copied", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.Copy(w, source("pong"))
		}, http.StatusOK, 4},
		{"copied, longer than what net/http sniffs", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.Copy(w, source(strings.Repeat("a", 10_000)))
		}, http.StatusOK, 10_000},
		{"flushed", func(w http.ResponseWriter, _ *http.Request) {
			assert.NoError(t, http.NewResponseController(w).Flush())
		}, http.StatusOK, 0},
		{"flushed, then set too late", func(w http.ResponseWriter, _ *http.Request) {
			assert.NoError(t, http.NewResponseController(w).Flush())
			w.WriteHeader(http.StatusInternalServerError)
		}, http.StatusOK, 0},
		{"never set", func(http.ResponseWriter, *http.Request) {}, http.StatusOK, 0},
		{"set after an informational one", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusEarlyHints)
			w.WriteHeader(http.StatusCreated)
		}, http.StatusCreated, 0},
		{"set twice", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusAccepted)
			w.WriteHeader(http.StatusInternalServerError)
		}, http.StatusAccepted, 0},
		{"set after one that isn't a status", func(w http.ResponseWriter, _ *http.Request) {
			assert.Panics(t, func() { w.WriteHeader(1000) })
			w.WriteHeader(http.StatusInternalServerError)
		}, http.StatusInternalServerError, 0},
		{"set after a copy that failed at once", func(w http.ResponseWriter, _ *http.Request) {
			_, err := io.Copy(w, failing{})
			assert.ErrorIs(t, err, errSource)

			w.WriteHeader(http.StatusBadGateway)
		}, http.StatusBadGateway, 0},
	}

	for _, tt := range tests {
		for protocol, http2 := range map[string]bool{"HTTP/1.1": false, "HTTP/2": true} {
			t.Run(tt.name+" over "+protocol, func(t *testing.T) {
				t.Parallel()

				var sent int

				records := site{handler: tt.handler, http2: http2}.run(t, func(client *http.Client, url string) {
					req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
					require.NoError(t, err)

					res, err := client.Do(req)
					require.NoError(t, err)

					body, err := io.ReadAll(res.Body)
					require.NoError(t, err)
					require.NoError(t, res.Body.Close())

					sent = res.StatusCode

					assert.Len(t, body, tt.size)
				})

				got := only(t, records)

				assert.Equal(t, tt.status, sent, "what the client got")
				assert.Equal(t, strconv.Itoa(tt.status), got.Attrs["status"])
				assert.Equal(t, strconv.Itoa(tt.size), got.Attrs["response_size"])
				assert.NotContains(t, got.Attrs, "aborted")
			})
		}
	}
}

func TestAnAbortedRequestHasAStatusOnlyWhenOneWasSent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		handler http.HandlerFunc
		status  string
		size    string
	}{
		{"after nothing", func(http.ResponseWriter, *http.Request) {}, "", "0"},
		{"after an informational status", answer(http.StatusEarlyHints), "", "0"},
		{"after a write", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("par")) }, "200", "3"},
		{"after a flush", func(w http.ResponseWriter, _ *http.Request) {
			assert.NoError(t, http.NewResponseController(w).Flush())
		}, "200", "0"},
		{"after a copy", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.Copy(w, source("par"))
		}, "200", "3"},
		{"after a copy that failed at once", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.Copy(w, failing{})
		}, "", "0"},
		{"after a status", answer(http.StatusNotFound), "404", "0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := site{handler: func(w http.ResponseWriter, r *http.Request) {
				tt.handler(w, r)
				panic(http.ErrAbortHandler)
			}}
			s.spec.Config.MinStatus = http.StatusInternalServerError

			got := only(t, s.run(t, get(t, "/")))

			assert.Equal(t, "true", got.Attrs["aborted"])
			assert.Equal(t, tt.size, got.Attrs["response_size"])

			if tt.status == "" {
				assert.NotContains(t, got.Attrs, "status")
			} else {
				assert.Equal(t, tt.status, got.Attrs["status"])
			}
		})
	}
}

// net/http ignores what a handler writes to a response whose connection it took over, so the client never gets it.
func TestAnErrorAfterAHijackIsntTheStatusSent(t *testing.T) {
	t.Parallel()

	rec := newRecorder(slog.LevelInfo)

	s := site{handler: func(w http.ResponseWriter, _ *http.Request) {
		conn, rw, err := http.NewResponseController(w).Hijack()

		if !assert.NoError(t, err) {
			return
		}

		defer func() { _ = conn.Close() }()

		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: test\r\n\r\n")
		_ = rw.Flush()

		_, err = rw.ReadByte()
		assert.Error(t, err, "the client left")

		http.Error(w, "read failed", http.StatusInternalServerError)

		_, _ = io.WriteString(w, "read failed")
		_, _ = io.Copy(w, source("read failed"))
	}}

	s.serve(t, rec, func(_ *http.Client, url string) {
		var dialer net.Dialer

		conn, err := dialer.DialContext(t.Context(), "tcp", strings.TrimPrefix(url, "http://"))
		require.NoError(t, err)

		_, err = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: test\r\nConnection: Upgrade\r\nUpgrade: test\r\n\r\n")
		require.NoError(t, err)

		line, err := bufio.NewReader(conn).ReadString('\n')
		require.NoError(t, err)
		assert.Equal(t, "HTTP/1.1 101 Switching Protocols\r\n", line)
		require.NoError(t, conn.Close())

		// A server doesn't wait for hijacked connections when it stops.
		require.Eventually(t, func() bool { return len(rec.all()) > 0 }, 5*time.Second, time.Millisecond)
	})

	got := only(t, rec.all())
	assert.Equal(t, "200", got.Attrs["status"])
	assert.Equal(t, "0", got.Attrs["response_size"])
}

// refusing is a response whose connection can't be taken over.
type refusing struct {
	http.ResponseWriter
}

func (refusing) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, http.ErrNotSupported
}

func TestAStatusAfterAFailedHijackIsTheOneSent(t *testing.T) {
	t.Parallel()

	s := site{
		handler: func(w http.ResponseWriter, _ *http.Request) {
			_, _, err := http.NewResponseController(w).Hijack()
			assert.ErrorIs(t, err, http.ErrNotSupported)

			http.Error(w, "no", http.StatusInternalServerError)
		},
		middleware: []httpserver.Middleware{httpserver.Ordered(-3000, httpserver.MiddlewareFunc(
			func(w http.ResponseWriter, r *http.Request, next http.Handler) {
				next.ServeHTTP(refusing{w}, r)
			},
		))},
	}

	got := only(t, s.run(t, get(t, "/")))
	assert.Equal(t, "500", got.Attrs["status"])
	assert.Equal(t, "3", got.Attrs["response_size"])
}
