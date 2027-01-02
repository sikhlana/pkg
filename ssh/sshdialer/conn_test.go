package sshdialer_test

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/nettest"

	"go.saifmahmud.name/pkg/ssh/sshclient"
	"go.saifmahmud.name/pkg/ssh/sshdialer"
)

// chunk is the most the connection asks for or hands over at once.
const chunk = 32 << 10

// inner stands in for sshclient's connection, as its documentation has it: it refuses deadlines, and closing it leaves a
// waiting read where it was. What it isn't given a func for, it has no way to do.
type inner struct {
	read       func(p []byte) (int, error)
	write      func(p []byte) (int, error)
	closeWrite func() error

	reads, closes atomic.Int32
}

var errNoDeadline = errors.New("deadline not supported")

func (i *inner) Read(p []byte) (int, error) {
	i.reads.Add(1)

	return i.read(p)
}

func (i *inner) Write(p []byte) (int, error) { return i.write(p) }

func (i *inner) CloseWrite() error { return i.closeWrite() }

func (i *inner) Close() error {
	i.closes.Add(1)

	return nil
}

func (*inner) LocalAddr() net.Addr { return &net.TCPAddr{} }

func (*inner) RemoteAddr() net.Addr { return &net.TCPAddr{} }

func (*inner) SetDeadline(time.Time) error { return errNoDeadline }

func (*inner) SetReadDeadline(time.Time) error { return errNoDeadline }

func (*inner) SetWriteDeadline(time.Time) error { return errNoDeadline }

// receiving returns an inner connection whose reads get what's sent to the channel, and io.EOF once it's closed.
func receiving() (*inner, chan<- string) {
	arriving := make(chan string)

	return &inner{read: func(p []byte) (int, error) {
		s, more := <-arriving

		if !more {
			return 0, io.EOF
		}

		return copy(p, s), nil
	}}, arriving
}

// sending returns an inner connection that keeps what's written to it, each write waiting for a result from the channel.
func sending() (*inner, *bytes.Buffer, chan<- error) {
	results := make(chan error)

	var sent bytes.Buffer

	return &inner{write: func(p []byte) (int, error) {
		if err := <-results; err != nil {
			return 0, err
		}

		return sent.Write(p)
	}}, &sent, results
}

func wrap(i *inner) net.Conn {
	return sshdialer.Wrap(i, "tcp", "db.internal:5432")
}

// written is what a write returned.
type written struct {
	n   int
	err error
}

// writing starts writing s to c, and returns a channel that gets what the write returns.
func writing(c net.Conn, s string) <-chan written {
	done := make(chan written, 1)

	go func() {
		n, err := c.Write([]byte(s))

		done <- written{n: n, err: err}
	}()

	return done
}

// requireOpError requires that err is a *net.OpError of op, naming the address dialled, and matches want.
func requireOpError(t *testing.T, err error, op string, want error) {
	t.Helper()

	opErr, isOpErr := err.(*net.OpError) //nolint:errorlint // callers such as go-redis take the error itself
	require.True(t, isOpErr, "%T: %v", err, err)
	assert.Equal(t, op, opErr.Op)
	assert.Equal(t, "db.internal:5432", opErr.Addr.String())
	require.ErrorIs(t, err, want)
}

func TestConnReadsOnlyWhenAsked(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		i, arriving := receiving()
		c := wrap(i)

		synctest.Wait()
		assert.Zero(t, i.reads.Load(), "a slow reader holds back its sender")

		go func() { arriving <- "hello" }()

		got := make([]byte, 2)

		for _, want := range []string{"he", "ll"} {
			n, err := c.Read(got)
			require.NoError(t, err)
			assert.Equal(t, want, string(got[:n]))
		}

		n, err := c.Read(got)
		require.NoError(t, err)
		assert.Equal(t, "o", string(got[:n]), "a read returns what there is")
		assert.EqualValues(t, 1, i.reads.Load())
	})
}

func TestConnKeepsWhatArrivesAfterADeadline(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		i, arriving := receiving()
		c := wrap(i)

		// As a pool checks an idle connection: a byte at most, for 5ms at most.
		for range 3 {
			require.NoError(t, c.SetReadDeadline(time.Now().Add(5*time.Millisecond)))

			n, err := c.Read(make([]byte, 1))
			requireOpError(t, err, "read", os.ErrDeadlineExceeded)
			assert.True(t, os.IsTimeout(err))
			assert.Zero(t, n)
			require.NoError(t, c.SetReadDeadline(time.Time{}))
		}

		assert.EqualValues(t, 1, i.reads.Load(), "the first read still waits, and the others waited for it")

		arriving <- "answer"

		got := make([]byte, 6)
		_, err := io.ReadFull(c, got)
		require.NoError(t, err)
		assert.Equal(t, "answer", string(got))

		close(arriving)

		_, err = c.Read(got)
		assert.Equal(t, io.EOF, err, "the other side ended the stream")
	})
}

func TestConnDeadlineEndsAReadUnderWay(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		i, arriving := receiving()
		c := wrap(i)
		ended := make(chan error, 1)

		go func() {
			_, err := c.Read(make([]byte, 1))

			ended <- err
		}()

		synctest.Wait()
		require.NoError(t, c.SetReadDeadline(time.Now().Add(time.Minute)))
		require.NoError(t, c.SetReadDeadline(time.Now().Add(time.Hour)), "a later one takes its place")
		time.Sleep(time.Hour - time.Nanosecond)
		synctest.Wait()
		assert.Empty(t, ended)

		time.Sleep(time.Nanosecond)
		requireOpError(t, <-ended, "read", os.ErrDeadlineExceeded)

		close(arriving)
	})
}

func TestConnWriteAfterATimedOutOne(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		i, sent, results := sending()
		c := wrap(i)

		require.NoError(t, c.SetWriteDeadline(time.Now().Add(time.Second)))

		first := []byte("first ")

		n, err := c.Write(first)
		requireOpError(t, err, "write", os.ErrDeadlineExceeded)
		assert.Equal(t, 6, n, "it's on its way, as what a kernel has taken is")
		copy(first, "reused")

		n, err = c.Write([]byte("never"))
		requireOpError(t, err, "write", os.ErrDeadlineExceeded)
		assert.Zero(t, n)

		require.NoError(t, c.SetWriteDeadline(time.Time{}))

		wrote := writing(c, "second")

		synctest.Wait()
		assert.Zero(t, sent.Len())

		results <- nil

		results <- nil

		assert.Equal(t, written{n: 6}, <-wrote)
		assert.Equal(t, "first second", sent.String())
	})
}

func TestConnWriteGetsTheFailureOfATimedOutOne(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		i, _, results := sending()
		c := wrap(i)

		require.NoError(t, c.SetWriteDeadline(time.Now().Add(time.Second)))

		_, err := c.Write([]byte("first"))
		requireOpError(t, err, "write", os.ErrDeadlineExceeded)
		require.NoError(t, c.SetWriteDeadline(time.Time{}))

		go func() { results <- sshclient.ErrConnectionLost }()

		for range 2 {
			n, writeErr := c.Write([]byte("second"))
			requireOpError(t, writeErr, "write", sshclient.ErrConnectionLost)
			assert.Zero(t, n, "nothing of it was sent")
		}
	})
}

func TestConnWriteReportsWhatWasSent(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("x", 2*chunk+1)

	t.Run("nothing on a lost connection", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			i, _, results := sending()

			go func() { results <- sshclient.ErrConnectionLost }()

			n, err := wrap(i).Write([]byte(long))
			requireOpError(t, err, "write", sshclient.ErrConnectionLost)
			assert.Zero(t, n)
		})
	})

	t.Run("all of it, a chunk at a time", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			i, sent, results := sending()

			go func() {
				for range 3 {
					results <- nil
				}
			}()

			n, err := wrap(i).Write([]byte(long))
			require.NoError(t, err)
			assert.Equal(t, len(long), n)
			assert.Equal(t, long, sent.String())
		})
	})

	t.Run("what went before the chunk a close ended", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			i, _, results := sending()
			c := wrap(i)
			wrote := writing(c, long)

			results <- nil

			synctest.Wait()
			require.NoError(t, c.Close())

			w := <-wrote
			requireOpError(t, w.err, "write", net.ErrClosed)
			assert.Equal(t, chunk, w.n)

			results <- net.ErrClosed // as sshclient ends the write, once its own close has
		})
	})
}

func TestConnCloseWriteFollowsWhatWasWritten(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		i, sent, results := sending()
		ended := ""
		i.closeWrite = func() error {
			ended = sent.String()

			return nil
		}
		c := wrap(i)

		require.NoError(t, c.SetWriteDeadline(time.Now().Add(time.Second)))

		_, err := c.Write([]byte("last words"))
		requireOpError(t, err, "write", os.ErrDeadlineExceeded)

		half, isHalf := c.(interface{ CloseWrite() error })
		require.True(t, isHalf)
		requireOpError(t, half.CloseWrite(), "close", os.ErrDeadlineExceeded)

		require.NoError(t, c.SetWriteDeadline(time.Time{}))

		go func() { results <- nil }()

		require.NoError(t, half.CloseWrite())
		assert.Equal(t, "last words", ended)
	})
}

func TestConnCloseEndsWhateverWaits(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		i, arriving := receiving()
		stuck := make(chan struct{})
		i.write = func([]byte) (int, error) {
			<-stuck

			return 0, net.ErrClosed
		}
		i.closeWrite = func() error { return errors.New("it waits for the write under way") }
		c := wrap(i)
		ended := make(chan error, 4)

		// Two of each, so one waits for its turn.
		for range 2 {
			go func() {
				_, err := c.Read(make([]byte, 1))

				ended <- err
			}()
			go func() {
				_, err := c.Write([]byte("x"))

				ended <- err
			}()
		}

		synctest.Wait()

		before := time.Now()

		require.NoError(t, c.Close())

		for range 4 {
			require.ErrorIs(t, <-ended, net.ErrClosed)
		}

		assert.Zero(t, time.Since(before), "at once")
		assert.EqualValues(t, 1, i.closes.Load())

		_, err := c.Read(make([]byte, 1))
		requireOpError(t, err, "read", net.ErrClosed)
		_, err = c.Write([]byte("x"))
		requireOpError(t, err, "write", net.ErrClosed)
		requireOpError(t, c.SetDeadline(time.Now()), "set", net.ErrClosed)
		requireOpError(t, c.Close(), "close", net.ErrClosed)
		assert.EqualValues(t, 1, i.closes.Load())

		close(arriving)
		close(stuck)
	})
}

func TestConnSaysHowAReadFailed(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		failures := []error{sshclient.ErrConnectionLost}
		i := &inner{read: func(p []byte) (int, error) {
			if len(failures) == 0 {
				return 0, io.EOF
			}

			return copy(p, "cut short"), failures[0]
		}}
		c := wrap(i)
		got := make([]byte, 20)

		n, err := c.Read(got)
		require.NoError(t, err)
		assert.Equal(t, "cut short", string(got[:n]), "what arrived comes first")

		for range 2 {
			_, err = c.Read(got)
			requireOpError(t, err, "read", sshclient.ErrConnectionLost)
		}

		assert.EqualValues(t, 1, i.reads.Load())
	})
}

func TestConnHasNoSocketAndNamesTheAddressDialled(t *testing.T) {
	t.Parallel()

	c := sshdialer.Wrap(&inner{}, "tcp4", "db.internal:5432")

	_, hasSocket := c.(syscall.Conn)
	assert.False(t, hasSocket, "a client would look at a descriptor that isn't there")
	assert.Equal(t, "tcp4", c.RemoteAddr().Network())
	assert.Equal(t, "db.internal:5432", c.RemoteAddr().String())
	assert.Equal(t, &net.TCPAddr{}, c.LocalAddr())
}

func TestConnOverATunnelPassesNettest(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	client := connect(t, s)

	nettest.TestConn(t, func() (net.Conn, net.Conn, func(), error) {
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			return nil, nil, nil, err
		}
		defer ln.Close()

		// The server connects before it says the tunnel is open.
		tunnel, err := client.DialContext(t.Context(), "tcp", ln.Addr().String())
		if err != nil {
			return nil, nil, nil, err
		}

		near := sshdialer.Wrap(tunnel, "tcp", ln.Addr().String())

		far, err := ln.Accept()
		if err != nil {
			return nil, nil, nil, err
		}

		return near, far, func() {
			_ = near.Close()
			_ = far.Close()
		}, nil
	})
}
