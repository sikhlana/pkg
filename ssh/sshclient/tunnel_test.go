package sshclient_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"go.saifmahmud.name/pkg/ssh/sshclient"
)

// listen returns the address of a listener that hands each connection to serve and then closes it.
func listen(t *testing.T, serve func(conn net.Conn)) string {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })

	go func() {
		for {
			conn, acceptErr := l.Accept()
			if acceptErr != nil {
				return
			}

			go func() {
				defer conn.Close()

				serve(conn)
			}()
		}
	}()

	return l.Addr().String()
}

// tunnelTo opens a connection to addr through client, and closes it when the test ends.
func tunnelTo(t *testing.T, client *sshclient.Client, addr string) net.Conn {
	t.Helper()

	conn, err := client.DialContext(t.Context(), "tcp", addr)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	return conn
}

// says returns a function that sends text and then holds the connection open until the test ends.
func says(t *testing.T, text string) func(conn net.Conn) {
	t.Helper()

	return func(conn net.Conn) {
		_, _ = io.WriteString(conn, text)

		<-t.Context().Done()
	}
}

// ends are the ways a client ends, each with what everything using it then fails with.
var ends = map[string]struct {
	end  func(s *server, client *sshclient.Client)
	want error
}{
	"lost":   {end: func(s *server, _ *sshclient.Client) { s.drop() }, want: sshclient.ErrConnectionLost},
	"closed": {end: func(_ *server, client *sshclient.Client) { _ = client.Close() }, want: sshclient.ErrClosed},
}

func TestATunnelledReadSaysWhenItWasCutShort(t *testing.T) {
	t.Parallel()

	for name, tt := range ends {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := startServer(t, serverOptions{})
			client := connect(t, s.spec(t))
			conn := tunnelTo(t, client, listen(t, says(t, "first half")))

			// The rest of what was sent has arrived with it.
			begun := make([]byte, len("first"))
			_, err := io.ReadFull(conn, begun)
			require.NoError(t, err)

			tt.end(s, client)

			rest, err := io.ReadAll(conn)
			assert.Equal(t, " half", string(rest))
			require.ErrorIs(t, err, tt.want)

			_, err = conn.Read(begun)
			require.ErrorIs(t, err, tt.want, "and so does the next")
		})
	}
}

func TestATunnelledReadThatIsWaitingWhenTheClientEnds(t *testing.T) {
	t.Parallel()

	for name, tt := range ends {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Whether x/crypto ends the stream or the client first is a race, so it's run a few times.
			for range 10 {
				s := startServer(t, serverOptions{})
				client := connect(t, s.spec(t))
				conn := tunnelTo(t, client, listen(t, says(t, "")))
				read := make(chan error, 1)

				go func() {
					_, err := conn.Read(make([]byte, 1))

					read <- err
				}()

				tt.end(s, client)
				require.ErrorIs(t, inTheEnd(t, read), tt.want)
			}
		})
	}
}

func TestEveryWaitingReadEndsWithTheTunnel(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		end  func(s *server, client *sshclient.Client, conn net.Conn, other chan<- struct{})
		want error
	}{
		"its client is lost": {
			end:  func(s *server, _ *sshclient.Client, _ net.Conn, _ chan<- struct{}) { s.drop() },
			want: sshclient.ErrConnectionLost,
		},
		"its client is closed": {
			end:  func(_ *server, client *sshclient.Client, _ net.Conn, _ chan<- struct{}) { _ = client.Close() },
			want: sshclient.ErrClosed,
		},
		"its own caller closes it": {
			end:  func(_ *server, _ *sshclient.Client, conn net.Conn, _ chan<- struct{}) { _ = conn.Close() },
			want: net.ErrClosed,
		},
		"the other side closes it": {
			end:  func(_ *server, _ *sshclient.Client, _ net.Conn, other chan<- struct{}) { close(other) },
			want: io.EOF,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := startServer(t, serverOptions{})
			client := connect(t, s.spec(t))
			other := make(chan struct{})
			conn := tunnelTo(t, client, listen(t, func(net.Conn) {
				select {
				case <-other:
				case <-t.Context().Done():
				}
			}))

			reads := readAtOnce(conn, 3)

			tt.end(s, client, conn, other)

			for range 3 {
				require.ErrorIs(t, inTheEnd(t, reads), tt.want)
			}
		})
	}
}

// readAtOnce starts n reads of conn, and returns a channel that gets what each fails with once they're all waiting.
func readAtOnce(conn net.Conn, n int) <-chan error {
	failed := make(chan error, n)

	for range n {
		go func() {
			_, err := conn.Read(make([]byte, 1))

			failed <- err
		}()
	}

	time.Sleep(100 * time.Millisecond) // long enough to be waiting

	return failed
}

func TestAReadWaitingItsTurnDoesntWaitForTheServer(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		end  func(client *sshclient.Client, conn net.Conn)
		want error
	}{
		"its client is closed":     {end: func(client *sshclient.Client, _ net.Conn) { _ = closing(client) }, want: sshclient.ErrClosed},
		"its own caller closes it": {end: func(_ *sshclient.Client, conn net.Conn) { _ = conn.Close() }, want: net.ErrClosed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := startServer(t, serverOptions{})
			client := connect(t, s.spec(t))
			conn := tunnelTo(t, client, listen(t, says(t, "")))

			// Close waits for a command the server never starts.
			s.steps[stepExec].shut()

			_ = background(t.Context(), client, []string{"sleep", "600"})
			s.awaitStep(t, stepExec, 1)

			reads := readAtOnce(conn, 3)

			s.answers.shut()

			began := time.Now()

			tt.end(client, conn)

			for range 2 {
				require.ErrorIs(t, promptly(t, reads), tt.want)
			}

			assert.Less(t, time.Since(began), time.Second)

			// The one that isn't waiting its turn waits for the server, or for Close.
			s.answers.open()
			require.ErrorIs(t, inTheEnd(t, reads), tt.want)
		})
	}
}

func TestReadsAtOnceLoseNothing(t *testing.T) {
	t.Parallel()

	sent := make([]byte, 4<<20)

	for i := range sent {
		sent[i] = byte(i * i >> 8)
	}

	t.Run("of a stream that ends", func(t *testing.T) {
		t.Parallel()

		client := connect(t, startServer(t, serverOptions{}).spec(t))
		conn := tunnelTo(t, client, listen(t, func(conn net.Conn) { _, _ = conn.Write(sent) }))

		got, err := drain(conn, 1000)
		require.ErrorIs(t, err, io.EOF)
		assert.Equal(t, histogram(sent), got)
	})

	t.Run("of what had arrived when the client ended", func(t *testing.T) {
		t.Parallel()

		some := sent[:8<<10] // arrives at once
		client := connect(t, startServer(t, serverOptions{}).spec(t))
		conn := tunnelTo(t, client, listen(t, says(t, string(some))))

		_, err := io.ReadFull(conn, make([]byte, 1))
		require.NoError(t, err)
		require.NoError(t, client.Close())

		got, err := drain(conn, 10)
		require.ErrorIs(t, err, sshclient.ErrClosed)
		assert.Equal(t, histogram(some[1:]), got)
	})
}

// drain reads conn to its end from three goroutines at once, size bytes at a time, and returns the histogram of what they
// read and what they all failed with.
func drain(conn net.Conn, size int) ([256]int, error) {
	var (
		mu     sync.Mutex
		all    []byte
		failed []error
		reads  sync.WaitGroup
	)

	for range 3 {
		reads.Go(func() {
			for {
				p := make([]byte, size)
				n, err := conn.Read(p)

				mu.Lock()

				all = append(all, p[:n]...)

				if err != nil {
					failed = append(failed, err)
				}

				mu.Unlock()

				if err != nil {
					return
				}
			}
		})
	}

	reads.Wait()

	return histogram(all), errors.Join(failed...)
}

// histogram returns how many times p holds each byte, which doesn't depend on their order.
func histogram(p []byte) [256]int {
	var h [256]int

	for _, b := range p {
		h[b]++
	}

	return h
}

func TestATunnelledStreamTheOtherSideEndsEndsNormally(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))
	conn := tunnelTo(t, client, greeter(t))

	assert.Equal(t, "hello", read(t, conn))

	for range 3 {
		_, err := conn.Read(make([]byte, 1))
		require.Equal(t, io.EOF, err, "bare, as io.Reader's callers compare it")
	}

	assert.Equal(t, 1, s.reached(stepKeepAlive), "the end is worked out once")

	s.drop()
	require.ErrorIs(t, waitFor(t, client), sshclient.ErrConnectionLost)

	_, err := conn.Read(make([]byte, 1))
	require.Equal(t, io.EOF, err, "it had ended before the client did")
}

func TestATunnelItsOwnCallerClosedDoesntWaitForTheServer(t *testing.T) {
	t.Parallel()

	t.Run("read after", func(t *testing.T) {
		t.Parallel()

		s := startServer(t, serverOptions{})
		conn := tunnelTo(t, connect(t, s.spec(t)), listen(t, says(t, "")))

		s.answers.shut()
		require.NoError(t, conn.Close())

		read := make(chan error, 1)

		go func() {
			_, err := conn.Read(make([]byte, 1))

			read <- err
		}()

		require.ErrorIs(t, promptly(t, read), net.ErrClosed)
	})

	t.Run("while its end is being worked out", func(t *testing.T) {
		t.Parallel()

		s := startServer(t, serverOptions{})
		conn := tunnelTo(t, connect(t, s.spec(t)), greeter(t))

		s.keepalives.shut()

		read := make(chan error, 1)

		go func() {
			_, err := io.ReadAll(conn)

			read <- err
		}()

		s.awaitStep(t, stepKeepAlive, 1)

		_ = conn.Close()

		require.ErrorIs(t, promptly(t, read), net.ErrClosed)
	})
}

func TestATunnelledWriteSaysWhyItFailed(t *testing.T) {
	t.Parallel()

	for name, tt := range ends {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := startServer(t, serverOptions{})
			client := connect(t, s.spec(t))
			conn := tunnelTo(t, client, listen(t, func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) }))

			wrote := make(chan error, 1)

			go func() {
				for {
					if _, err := conn.Write(make([]byte, 1<<10)); err != nil {
						wrote <- err

						return
					}
				}
			}()

			tt.end(s, client)
			require.ErrorIs(t, inTheEnd(t, wrote), tt.want)
		})
	}

	t.Run("its own fault", func(t *testing.T) {
		t.Parallel()

		client := connect(t, startServer(t, serverOptions{}).spec(t))
		conn := tunnelTo(t, client, listen(t, func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) }))

		require.NoError(t, closeWrite(t, conn))

		_, err := conn.Write([]byte("more"))
		require.ErrorIs(t, err, syscall.EPIPE)
		require.NotErrorIs(t, err, sshclient.ErrConnectionLost)
		require.NotErrorIs(t, err, sshclient.ErrClosed)
		require.NotContains(t, err.Error(), "other side")
		requireUp(t, client)
	})

	t.Run("closed by the other side", func(t *testing.T) {
		t.Parallel()

		client := connect(t, startServer(t, serverOptions{}).spec(t))
		conn := tunnelTo(t, client, greeter(t))
		assert.Equal(t, "hello", read(t, conn))

		// A copy takes a bare io.EOF for the end of its source, and says it all went well.
		_, err := io.Copy(conn, endless{})
		require.ErrorIs(t, err, syscall.EPIPE)
		require.NotErrorIs(t, err, io.EOF)
		require.ErrorContains(t, err, "other side")

		err = closeWrite(t, conn)
		require.ErrorIs(t, err, syscall.EPIPE)
		require.ErrorContains(t, err, "other side")
		requireUp(t, client)
	})

	t.Run("ended once the other side has closed", func(t *testing.T) {
		t.Parallel()

		conn := tunnelTo(t, connect(t, startServer(t, serverOptions{}).spec(t)), greeter(t))
		assert.Equal(t, "hello", read(t, conn))

		var err error

		// The end of what it sent can come before the close.
		require.Eventually(t, func() bool {
			err = closeWrite(t, conn)

			return err != nil
		}, eventually, poll)

		require.ErrorIs(t, err, syscall.EPIPE)
		require.NotErrorIs(t, err, io.EOF)
	})
}

func TestTunnelledWritesEndWithTheClientBeforeItsConnectionDoes(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))
	idle, stuck := tunnelTo(t, client, listen(t, says(t, ""))), tunnelTo(t, client, listen(t, says(t, "")))

	blocked := make(chan error, 1)

	go func() {
		_, err := stuck.Write(make([]byte, 64<<20))

		blocked <- err
	}()

	// Close waits for a command the server never starts, which leaves the connection open meanwhile.
	s.steps[stepExec].shut()

	_ = background(t.Context(), client, []string{"sleep", "600"})
	s.awaitStep(t, stepExec, 1)

	closed := closing(client)
	require.NoError(t, waitFor(t, client))

	_, err := idle.Write([]byte("after"))
	require.ErrorIs(t, err, sshclient.ErrClosed)
	require.ErrorIs(t, closeWrite(t, idle), sshclient.ErrClosed)
	require.ErrorIs(t, <-blocked, sshclient.ErrClosed)

	select {
	case <-closed:
		require.FailNow(t, "the connection has closed already")
	default:
	}

	require.NoError(t, inTheEnd(t, closed))
}

func TestWritesAtOnceArriveWhole(t *testing.T) {
	t.Parallel()

	const writers, each, size = 4, 500, 1000

	got := make(chan []byte, 1)
	client := connect(t, startServer(t, serverOptions{}).spec(t))
	conn := tunnelTo(t, client, listen(t, func(conn net.Conn) {
		b, _ := io.ReadAll(conn)

		got <- b
	}))

	wrote := make(chan error, writers*each)

	for i := range writers {
		go func() {
			block := bytes.Repeat([]byte{'a' + byte(i)}, size)

			for range each {
				_, err := conn.Write(block)

				wrote <- err
			}
		}()
	}

	for range writers * each {
		require.NoError(t, <-wrote)
	}

	require.NoError(t, closeWrite(t, conn))

	// net.Conn's methods can be called at once, so each write is one run of its own letter.
	received := <-got
	require.Len(t, received, writers*each*size)

	for block := range slices.Chunk(received, size) {
		require.Equal(t, bytes.Repeat(block[:1], size), block)
	}
}

func TestABlockedWriteStopsNeitherReadsNorClose(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))
	conn := tunnelTo(t, client, listen(t, says(t, "hello")))

	// The other side reads nothing, so in the end nothing more can be sent.
	first, second := make(chan error, 1), make(chan error, 1)

	go func() {
		_, err := conn.Write(make([]byte, 64<<20))

		first <- err
	}()

	greeting := make([]byte, len("hello"))
	_, err := io.ReadFull(conn, greeting)
	require.NoError(t, err)

	select {
	case <-first:
		require.FailNow(t, "the write isn't blocked")
	case <-time.After(100 * time.Millisecond):
	}

	// It writes until it can't, since which of the two gets its turn first is up to the scheduler.
	go func() {
		for {
			if _, writeErr := conn.Write([]byte("after it")); writeErr != nil {
				second <- writeErr

				return
			}
		}
	}()

	closed := make(chan error, 1)

	go func() { closed <- conn.Close() }()

	require.NoError(t, promptly(t, closed))
	require.ErrorIs(t, promptly(t, second), net.ErrClosed)
	require.ErrorIs(t, inTheEnd(t, first), net.ErrClosed)
}

func TestClosingATunnelNeverWaitsForTheLink(t *testing.T) {
	t.Parallel()

	for name, work := range map[string]func(t *testing.T, conn net.Conn) error{
		"a write": func(_ *testing.T, conn net.Conn) error {
			sent := make([]byte, 1<<20)
			_, err := conn.Write(sent)

			clear(sent) // it's the caller's again, whatever is still being sent

			return err
		},
		"the end of its writing": closeWrite,
	} {
		t.Run("while "+name+" is blocked", func(t *testing.T) {
			t.Parallel()

			writes := newGate()
			client := connect(t, startServer(t, serverOptions{}).spec(t), stuckLink(writes))
			conn, received := receiver(t, client)

			writes.shut()

			blocked := make(chan error, 1)

			go func() { blocked <- work(t, conn) }()

			select {
			case <-blocked:
				require.FailNow(t, "it isn't blocked")
			case <-time.After(100 * time.Millisecond):
			}

			require.NoError(t, promptly(t, closing(conn)))
			require.ErrorIs(t, promptly(t, blocked), net.ErrClosed)

			// The close is still sent, once the link moves again.
			writes.open()
			assert.True(t, strings.HasPrefix(<-received, "before it"))
			requireUp(t, client)
		})
	}

	t.Run("and leaves nothing once the client ends", func(t *testing.T) {
		t.Parallel()

		writes := newGate()
		spec := startServer(t, serverOptions{}).spec(t)

		var client *sshclient.Client

		left := track(t, func() { client = connect(t, spec, stuckLink(writes)) })
		conn, received := receiver(t, client)

		writes.shut()

		left.add(func() {
			go func() { _, _ = conn.Write(make([]byte, 1<<20)) }()
		})
		time.Sleep(100 * time.Millisecond) // long enough for the write to be blocked
		left.add(func() { require.NoError(t, promptly(t, closing(conn))) })

		require.NoError(t, client.Close())
		assert.Equal(t, "before it", <-received)
		left.requireNone(t)
	})
}

// receiver opens a connection through client, writes "before it" on it, and returns it with a channel that gets
// everything the other side received once it was told that the connection had ended.
func receiver(t *testing.T, client *sshclient.Client) (net.Conn, <-chan string) {
	t.Helper()

	received := make(chan string, 1)
	conn := tunnelTo(t, client, listen(t, func(conn net.Conn) {
		all, _ := io.ReadAll(conn)

		received <- string(all)
	}))

	_, err := io.WriteString(conn, "before it")
	require.NoError(t, err)

	return conn, received
}

// closing closes c in a goroutine, and returns a channel that gets what that returned.
func closing(c io.Closer) <-chan error {
	closed := make(chan error, 1)

	go func() { closed <- c.Close() }()

	return closed
}

func TestWhatWasWrittenBeforeATunnelIsClosedArrives(t *testing.T) {
	t.Parallel()

	received := make(chan int, 1)
	client := connect(t, startServer(t, serverOptions{}).spec(t))
	addr := listen(t, func(conn net.Conn) {
		n, _ := io.Copy(io.Discard, conn)

		received <- int(n)
	})

	for range 20 {
		conn := tunnelTo(t, client, addr)

		n, err := conn.Write(make([]byte, 1<<20+1))
		require.NoError(t, err)
		require.Equal(t, 1<<20+1, n)
		require.NoError(t, conn.Close())
		require.Equal(t, n, <-received)
	}
}

func TestClosingATunnel(t *testing.T) {
	t.Parallel()

	// closeTwice closes conn as a caller with a deferred Close does.
	closeTwice := func(t *testing.T, conn net.Conn) {
		t.Helper()

		require.NoError(t, conn.Close())
		require.ErrorIs(t, conn.Close(), net.ErrClosed)
		require.ErrorIs(t, closeWrite(t, conn), net.ErrClosed)
	}

	t.Run("while it's open", func(t *testing.T) {
		t.Parallel()

		closeTwice(t, tunnelTo(t, connect(t, startServer(t, serverOptions{}).spec(t)), listen(t, says(t, ""))))
	})

	t.Run("once the other side has", func(t *testing.T) {
		t.Parallel()

		conn := tunnelTo(t, connect(t, startServer(t, serverOptions{}).spec(t)), greeter(t))
		assert.Equal(t, "hello", read(t, conn))
		closeTwice(t, conn)
	})

	for name, tt := range ends {
		t.Run("once the client is "+name, func(t *testing.T) {
			t.Parallel()

			s := startServer(t, serverOptions{})
			client := connect(t, s.spec(t))
			conn := tunnelTo(t, client, listen(t, says(t, "")))

			tt.end(s, client)
			_ = waitFor(t, client)

			require.ErrorIs(t, closeWrite(t, conn), tt.want)
			closeTwice(t, conn)
		})
	}
}

// closeWrite ends conn's stream to the other side, the way callers such as proxies do.
func closeWrite(t *testing.T, conn net.Conn) error {
	t.Helper()

	half, ok := conn.(interface{ CloseWrite() error })
	require.True(t, ok)

	return half.CloseWrite()
}

func TestATunnelIsStillReadAfterItsWritingEnds(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))
	conn := tunnelTo(t, client, listen(t, func(conn net.Conn) {
		request, _ := io.ReadAll(conn)
		_, _ = io.WriteString(conn, "got "+string(request))
	}))

	_, err := io.WriteString(conn, "it all")
	require.NoError(t, err)

	require.NoError(t, closeWrite(t, conn))
	assert.Equal(t, "got it all", read(t, conn))
}

func TestAClientIsLostWhenTheOneCarryingItIsClosed(t *testing.T) {
	t.Parallel()

	for name, tt := range ends {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			outer, inner := startServer(t, serverOptions{}), startServer(t, serverOptions{})
			first := connect(t, outer.spec(t))
			second := connect(t, inner.spec(t), sshclient.WithDialContext(first.DialContext))

			tt.end(outer, first)

			// Its own caller hasn't closed it, although its cause says that the other one was.
			err := waitFor(t, second)
			require.ErrorIs(t, err, sshclient.ErrConnectionLost)
			require.ErrorIs(t, err, tt.want, "with why the one carrying it ended")
			require.ErrorIs(t, second.Run(t.Context(), []string{"true"}), sshclient.ErrConnectionLost)
			require.NoError(t, second.Close())
			require.ErrorIs(t, second.Wait(), sshclient.ErrConnectionLost)
		})
	}
}

func TestARefusalByTheServerCarryingTheClientIsntThisOnes(t *testing.T) {
	t.Parallel()

	var broken atomic.Bool

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t), sshclient.WithDialContext(
		func(ctx context.Context, network, addr string) (net.Conn, error) {
			var d net.Dialer

			conn, err := d.DialContext(ctx, network, addr)

			return &brokenConn{
				Conn: conn, reads: true, broken: &broken,
				err: fmt.Errorf("carrying: %w", &ssh.OpenChannelError{Reason: ssh.Prohibited}),
			}, err
		},
	))

	broken.Store(true)

	// A refusal by this client's own server would show that it's up.
	_, err := client.DialContext(t.Context(), "tcp", "127.0.0.1:1")
	require.ErrorIs(t, err, sshclient.ErrConnectionLost)
}

func TestAReadersFailureIsntTheCommands(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))

	// As when one command's output is another's input, and the first fails.
	first := client.Run(t.Context(), []string{"false"})
	require.Error(t, first)

	err := client.Run(t.Context(), []string{"sh", "-c", "cat; echo noise >&2"},
		sshclient.WithStdin(failingReader{errors.Join(first)}))

	require.ErrorIs(t, err, first)
	assert.NotContains(t, err.Error(), "noise", "this program didn't fail")
}
