package redisclient_test

import (
	"errors"
	"io"
	"net"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/redis/redisclient"
)

// countedConn counts the reads of one end of a [net.Pipe].
type countedConn struct {
	net.Conn

	reads   atomic.Int32
	refuses error // what it refuses a deadline with
}

func (c *countedConn) SetReadDeadline(at time.Time) error {
	if c.refuses != nil {
		return c.refuses
	}

	// A pipe refuses a deadline once its other end has closed, which a connection over a network doesn't.
	if err := c.Conn.SetReadDeadline(at); !errors.Is(err, io.ErrClosedPipe) {
		return err
	}

	return nil
}

func (c *countedConn) Read(b []byte) (int, error) {
	c.reads.Add(1)

	return c.Conn.Read(b)
}

// pipe returns a connection with no socket, checked, the connection beneath it, and the server's end.
func pipe(t *testing.T) (net.Conn, *countedConn, net.Conn) {
	t.Helper()

	near, far := net.Pipe()
	beneath := &countedConn{Conn: near}

	t.Cleanup(func() {
		_ = near.Close()
		_ = far.Close()
	})

	return redisclient.Checked(beneath), beneath, far
}

// ask asks conn what go-redis does before it reuses a pooled connection, and returns the answer.
func ask(t *testing.T, conn net.Conn) error {
	t.Helper()

	sysConn, isSysConn := conn.(syscall.Conn)
	require.True(t, isSysConn, "go-redis asks only a syscall.Conn")

	raw, err := sysConn.SyscallConn()
	require.NoError(t, err)

	nothing := func(uintptr) { assert.Fail(t, "there's no descriptor to call this with") }

	require.ErrorIs(t, raw.Control(nothing), errors.ErrUnsupported)
	require.ErrorIs(t, raw.Write(func(uintptr) bool { nothing(0); return true }), errors.ErrUnsupported)

	return raw.Read(func(uintptr) bool { nothing(0); return true })
}

func TestIdleConnectionIsChecked(t *testing.T) {
	t.Parallel()

	t.Run("still good", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			conn, beneath, far := pipe(t)

			time.Sleep(time.Second)
			require.NoError(t, ask(t, conn))
			assert.EqualValues(t, 1, beneath.reads.Load())

			// A deadline left behind would end this long before the server answers.
			go func() {
				time.Sleep(time.Hour)

				_, _ = far.Write([]byte("answer"))
			}()

			got := make([]byte, 6)

			_, err := io.ReadFull(conn, got)

			require.NoError(t, err)
			assert.Equal(t, "answer", string(got), "the check took nothing")
		})
	})

	t.Run("closed by the server", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			conn, _, far := pipe(t)

			require.NoError(t, far.Close())
			time.Sleep(time.Second)
			require.ErrorIs(t, ask(t, conn), io.EOF)
		})
	})

	t.Run("sent something by the server", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			conn, _, far := pipe(t)

			go func() { _, _ = far.Write([]byte("-ERR max number of clients reached\r\n")) }()

			time.Sleep(time.Second)
			require.ErrorContains(t, ask(t, conn), "unexpected data")
		})
	})

	t.Run("sent a push by the server", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			conn, beneath, far := pipe(t)

			const pushed = ">2\r\n$10\r\ninvalidate\r\n*1\r\n$3\r\nkey\r\n"

			go func() { _, _ = far.Write([]byte(pushed)) }()

			time.Sleep(time.Second)
			require.NoError(t, ask(t, conn))

			time.Sleep(time.Hour)
			require.NoError(t, ask(t, conn), "it's still waiting")
			assert.EqualValues(t, 1, beneath.reads.Load(), "one that's known isn't looked for again")

			got := make([]byte, len(pushed))

			_, err := io.ReadFull(conn, got)

			require.NoError(t, err)
			assert.Equal(t, pushed, string(got), "it arrives whole")
		})
	})

	t.Run("once in a second", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			conn, beneath, _ := pipe(t)

			time.Sleep(time.Second)
			require.NoError(t, ask(t, conn))
			require.NoError(t, ask(t, conn))
			assert.EqualValues(t, 1, beneath.reads.Load(), "a check counts as use")

			time.Sleep(time.Second)
			require.NoError(t, ask(t, conn))
			assert.EqualValues(t, 2, beneath.reads.Load())
		})
	})

	t.Run("that takes no deadline", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			conn, beneath, _ := pipe(t)

			beneath.refuses = errors.New("no deadlines here")

			time.Sleep(time.Second)
			require.ErrorIs(t, ask(t, conn), beneath.refuses)
			assert.Zero(t, beneath.reads.Load(), "a read with no limit could wait for ever")
		})
	})
}

func TestConnectionBeingReadIsNotChecked(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		conn, beneath, far := pipe(t)
		got := make(chan string, 1)

		go func() {
			b := make([]byte, 6)
			n, _ := conn.Read(b)

			got <- string(b[:n])
		}()

		time.Sleep(time.Minute)
		require.NoError(t, ask(t, conn), "it's taken for a good one")
		assert.EqualValues(t, 1, beneath.reads.Load(), "the check didn't read beside it")

		_, err := far.Write([]byte("answer"))
		require.NoError(t, err)
		assert.Equal(t, "answer", <-got, "and left it its deadline")
	})
}

// lostConn is a connection whose keep-alive had no answer. Its error is a timeout, though no deadline passed.
type lostConn struct{ net.Conn }

func (lostConn) SetReadDeadline(time.Time) error { return nil }

func (lostConn) Read([]byte) (int, error) {
	return 0, &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ETIMEDOUT)}
}

func TestConnectionLostToAKeepAliveIsNotAGoodOne(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		conn := redisclient.Checked(lostConn{})

		time.Sleep(time.Second)
		require.ErrorIs(t, ask(t, conn), syscall.ETIMEDOUT)
	})
}

func TestConnectionInUseWithinASecondIsNotRead(t *testing.T) {
	t.Parallel()

	const almost = time.Second - time.Millisecond

	tests := map[string]func(t *testing.T, conn, far net.Conn){
		"since it opened": func(*testing.T, net.Conn, net.Conn) {},
		"since a read": func(t *testing.T, conn, far net.Conn) {
			t.Helper()

			go func() {
				time.Sleep(time.Minute)

				_, _ = far.Write([]byte("x"))
			}()

			_, err := conn.Read(make([]byte, 1))
			require.NoError(t, err)
		},
		"since a write": func(t *testing.T, conn, far net.Conn) {
			t.Helper()

			go func() {
				time.Sleep(time.Minute)

				_, _ = far.Read(make([]byte, 1))
			}()

			_, err := conn.Write([]byte("x"))
			require.NoError(t, err)
		},
	}

	for name, use := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				conn, beneath, far := pipe(t)

				use(t, conn, far)

				before := beneath.reads.Load()

				require.NoError(t, far.Close())
				time.Sleep(almost)
				require.NoError(t, ask(t, conn), "it's taken for a good one")
				assert.Equal(t, before, beneath.reads.Load(), "the check read nothing")

				time.Sleep(time.Second - almost)
				require.ErrorIs(t, ask(t, conn), io.EOF)
			})
		})
	}
}

func TestConnectionWithASocketIsLeftAlone(t *testing.T) {
	t.Parallel()

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })

	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", l.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	assert.Same(t, conn, redisclient.Checked(conn), "go-redis checks its socket")
}
