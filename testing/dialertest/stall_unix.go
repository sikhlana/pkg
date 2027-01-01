//go:build unix

package dialertest

import (
	"errors"
	"net"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

// stall returns an address on 127.0.0.1 that neither accepts a connection nor refuses it until the case ends, so a dial
// of it waits. It's a listener that accepts nothing, whose queue is cut to the shortest there is and then filled, after
// which the kernel leaves whatever else arrives unanswered.
func stall(t *testing.T) string {
	t.Helper()

	const (
		// The queue holds a connection or two, depending on the kernel.
		most = 16

		// unanswered is how many connections in a row have to go unanswered for the queue to count as full.
		unanswered = 3
	)

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err, "listening at an address that never answers")
	t.Cleanup(func() { _ = ln.Close() })

	raw, err := ln.(*net.TCPListener).SyscallConn() //nolint:errcheck // a tcp listener is one
	require.NoError(t, err)

	var listenErr error

	require.NoError(t, raw.Control(func(fd uintptr) { listenErr = syscall.Listen(int(fd), 1) }))
	require.NoError(t, listenErr, "shortening the queue of an address that never answers")

	answering := listen(t)
	waiting := 0

	for range most {
		fd := startConnecting(t, ln.Addr())

		// 127.0.0.1 delivers in order, so by the time a connection begun later is up, this one is too, or it never will be.
		// Time can't tell, since a busy machine may take any amount of it to answer.
		later, dialErr := (&net.Dialer{}).DialContext(t.Context(), "tcp", answering.Addr().String())
		require.NoError(t, dialErr, "dialling a server that answers")
		require.NoError(t, later.Close())

		if _, err = syscall.Getpeername(fd); !errors.Is(err, syscall.ENOTCONN) {
			require.NoError(t, err, "asking whether a connection was answered")

			waiting = 0

			continue
		}

		if waiting++; waiting == unanswered {
			return ln.Addr().String()
		}
	}

	require.FailNow(t, "an address meant never to answer goes on answering")

	return ""
}

// startConnecting begins a connection to addr and returns its socket without waiting for an answer. The kernel goes on
// trying until the case ends, so a connection that wasn't answered takes any room that comes up before a later one can.
func startConnecting(t *testing.T, addr net.Addr) int {
	t.Helper()

	to := addr.(*net.TCPAddr).AddrPort() //nolint:errcheck // a tcp listener's address is one

	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	require.NoError(t, err, "making a socket")
	t.Cleanup(func() { _ = syscall.Close(fd) })

	syscall.CloseOnExec(fd)
	require.NoError(t, syscall.SetNonblock(fd, true))

	err = syscall.Connect(fd, &syscall.SockaddrInet4{Port: int(to.Port()), Addr: to.Addr().As4()})

	if !errors.Is(err, syscall.EINPROGRESS) {
		require.NoError(t, err, "connecting to an address that never answers")
	}

	return fd
}
