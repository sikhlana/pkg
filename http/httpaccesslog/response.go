package httpaccesslog

import (
	"bufio"
	"io"
	"net"
	"net/http"

	"github.com/felixge/httpsnoop"
)

// response is what a handler has sent, following what net/http does with each call.
type response struct {
	// status is the final status sent, and zero until one is.
	status int
	// size is how many bytes of body were written.
	size int64
	// hijacked is whether the handler took the connection over, after which net/http sends nothing it's given.
	hijacked bool
}

// watch returns w, with exactly the optional interfaces it has, recording what goes through it in s.
func (s *response) watch(w http.ResponseWriter) http.ResponseWriter {
	return httpsnoop.Wrap(w, httpsnoop.Hooks{
		WriteHeader: func(next httpsnoop.WriteHeaderFunc) httpsnoop.WriteHeaderFunc {
			return func(code int) {
				// First, since it panics on a code that isn't a status, and then sends none.
				next(code)

				// An informational status goes ahead of the final one, but a 101 is final.
				if code >= http.StatusOK || code == http.StatusSwitchingProtocols {
					s.send(code)
				}
			}
		},
		Write: func(next httpsnoop.WriteFunc) httpsnoop.WriteFunc {
			return func(b []byte) (int, error) {
				s.send(http.StatusOK)

				n, err := next(b)
				s.count(int64(n))

				return n, err
			}
		},
		WriteString: func(next httpsnoop.WriteStringFunc) httpsnoop.WriteStringFunc {
			return func(text string) (int, error) {
				s.send(http.StatusOK)

				n, err := next(text)
				s.count(int64(n))

				return n, err
			}
		},
		ReadFrom: func(next httpsnoop.ReadFromFunc) httpsnoop.ReadFromFunc {
			return func(src io.Reader) (int64, error) {
				n, err := next(src)
				s.count(n)

				// Unlike a write, a copy of nothing sends nothing, so a handler whose source failed can still answer.
				if n > 0 {
					s.send(http.StatusOK)
				}

				return n, err
			}
		},
		// httpsnoop runs it for FlushError too.
		Flush: func(next httpsnoop.FlushFunc) httpsnoop.FlushFunc {
			return func() {
				s.send(http.StatusOK)
				next()
			}
		},
		Hijack: func(next httpsnoop.HijackFunc) httpsnoop.HijackFunc {
			return func() (net.Conn, *bufio.ReadWriter, error) {
				conn, rw, err := next()
				s.hijacked = s.hijacked || err == nil

				return conn, rw, err
			}
		},
	})
}

// send records status as the one sent, unless one was sent before it or the connection was taken over.
func (s *response) send(status int) {
	if s.status == 0 && !s.hijacked {
		s.status = status
	}
}

// count adds n bytes of body, unless the connection was taken over.
func (s *response) count(n int64) {
	if !s.hijacked {
		s.size += n
	}
}
