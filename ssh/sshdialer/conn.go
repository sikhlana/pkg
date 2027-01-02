package sshdialer

import (
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"time"
)

// maxChunk is the most a connection asks for, or hands over, at once, in bytes: what sshclient sends at once itself.
const maxChunk = 32 << 10

// conn is a connection through an SSH server that keeps all of [net.Conn]'s contract. sshclient's own refuses deadlines,
// and closing it leaves a waiting read where it was. So each of its reads and writes runs in a goroutine, and the caller
// waits for that, for a deadline or for the close, whichever is first.
type conn struct {
	inner  net.Conn
	remote address

	closing sync.Once
	closed  chan struct{}

	readDeadline, writeDeadline *deadline

	// reading and writing are held by the read and the write in progress, and guard what follows each.
	reading chan struct{}

	// arriving is the inner read under way, or nil. One that outlasts its caller's deadline goes on, for the next read.
	arriving chan result
	buf      []byte

	// left is what of buf no read has taken yet, and readErr what ended the stream after it.
	left    []byte
	readErr error

	writing chan struct{}

	// leaving is the inner write under way, or nil, and chunk what it's sending. One that outlasts its caller's deadline
	// goes on, and the next write waits for it, so that nothing is sent out of order.
	leaving  chan result
	chunk    []byte
	writeErr error
}

// result is what an inner read or write returned.
type result struct {
	n   int
	err error
}

// address is the address a connection was dialled at, as the client gave it. It means something only on the SSH server's
// side, which is where another dial of it goes too.
type address struct{ network, addr string }

// Network returns the dial's network.
func (a address) Network() string { return a.network }

// String returns the dial's address.
func (a address) String() string { return a.addr }

// newConn returns inner, sshclient's connection to addr, as one that keeps net.Conn's contract.
func newConn(inner net.Conn, network, addr string) *conn {
	return &conn{
		inner:         inner,
		remote:        address{network: network, addr: addr},
		closed:        make(chan struct{}),
		readDeadline:  newDeadline(),
		writeDeadline: newDeadline(),
		reading:       make(chan struct{}, 1),
		writing:       make(chan struct{}, 1),
	}
}

// Read reads from the connection, after any other read. It asks for more only when a caller waits and nothing is left, so
// a slow reader holds back its sender. What arrives after a deadline is the next read's. It returns a bare [io.EOF] only
// when the other side ended the stream.
func (c *conn) Read(p []byte) (int, error) {
	if err := c.take(c.reading, c.readDeadline); err != nil {
		return 0, c.failure("read", err)
	}

	defer func() { <-c.reading }()

	if len(p) == 0 {
		return 0, nil
	}

	if err := c.fill(); err != nil {
		return 0, c.failure("read", err)
	}

	n := copy(p, c.left)
	c.left = c.left[n:]

	return n, nil
}

// Write writes to the connection, after any other write, and returns how much was sent. When its deadline passes, what's
// on its way then counts, as what a kernel has taken does, and a failure it meets is the next write's.
func (c *conn) Write(p []byte) (int, error) {
	if err := c.take(c.writing, c.writeDeadline); err != nil {
		return 0, c.failure("write", err)
	}

	defer func() { <-c.writing }()

	// One that outlasted an earlier deadline goes first.
	if _, err := c.sent(); err != nil {
		return 0, c.failure("write", err)
	}

	written := 0

	for len(p) > 0 {
		// The inner write can outlast this one, when p is the caller's again, so it's given a copy.
		c.chunk = append(c.chunk[:0], p[:min(len(p), maxChunk)]...)
		c.leaving = begin(c.inner.Write, c.chunk)

		n, err := c.sent()
		written += n

		if err != nil {
			return written, c.failure("write", err)
		}

		p = p[n:]
	}

	return written, nil
}

// CloseWrite ends the stream to the other side, after any write under way. The other side can still send.
func (c *conn) CloseWrite() error {
	if err := c.take(c.writing, c.writeDeadline); err != nil {
		return c.failure("close", err)
	}

	defer func() { <-c.writing }()

	if _, err := c.sent(); err != nil {
		return c.failure("close", err)
	}

	half, ok := c.inner.(interface{ CloseWrite() error })

	if !ok {
		return c.failure("close", errors.ErrUnsupported)
	}

	c.chunk = c.chunk[:0]
	c.leaving = begin(func([]byte) (int, error) { return 0, half.CloseWrite() }, nil)

	_, err := c.sent()

	return c.failure("close", err)
}

// Close closes the connection at once, ending every read and write that waits.
func (c *conn) Close() error {
	err := net.ErrClosed

	c.closing.Do(func() {
		close(c.closed)

		err = c.inner.Close()
	})

	return c.failure("close", err)
}

// LocalAddr returns sshclient's, which is zero: the connection's near end is the SSH server.
func (c *conn) LocalAddr() net.Addr { return c.inner.LocalAddr() }

// RemoteAddr returns the address dialled, as the client gave it.
func (c *conn) RemoteAddr() net.Addr { return c.remote }

// SetDeadline sets both deadlines.
func (c *conn) SetDeadline(at time.Time) error {
	return c.setDeadlines(at, c.readDeadline, c.writeDeadline)
}

// SetReadDeadline sets the deadline of reads, the one under way included.
func (c *conn) SetReadDeadline(at time.Time) error {
	return c.setDeadlines(at, c.readDeadline)
}

// SetWriteDeadline sets the deadline of writes, the one under way included.
func (c *conn) SetWriteDeadline(at time.Time) error {
	return c.setDeadlines(at, c.writeDeadline)
}

func (c *conn) setDeadlines(at time.Time, deadlines ...*deadline) error {
	select {
	case <-c.closed:
		return c.failure("set", net.ErrClosed)
	default:
	}

	for _, d := range deadlines {
		d.set(at)
	}

	return nil
}

// take takes turn, unless the connection is closed or d has passed, or is before the turn comes.
func (c *conn) take(turn chan<- struct{}, d *deadline) error {
	over := d.passed()

	// A deadline that has passed fails a call that needn't wait too.
	select {
	case <-c.closed:
		return net.ErrClosed
	case <-over:
		return os.ErrDeadlineExceeded
	default:
	}

	select {
	case turn <- struct{}{}:
		return nil
	case <-c.closed:
		return net.ErrClosed
	case <-over:
		return os.ErrDeadlineExceeded
	}
}

// fill waits until something is left to read, or returns why nothing more will be, or not yet. The read in progress
// calls it.
func (c *conn) fill() error {
	for len(c.left) == 0 {
		if c.readErr != nil {
			return c.readErr
		}

		if c.arriving == nil {
			if c.buf == nil {
				c.buf = make([]byte, maxChunk)
			}

			c.arriving = begin(c.inner.Read, c.buf)
		}

		select {
		case r := <-c.arriving:
			c.arriving, c.left, c.readErr = nil, c.buf[:r.n], r.err
		case <-c.closed:
			return net.ErrClosed
		case <-c.readDeadline.passed():
			return os.ErrDeadlineExceeded
		}
	}

	return nil
}

// sent waits for the inner write under way, if there is one, and returns what became of it, or what ended an earlier
// one. The write in progress calls it.
func (c *conn) sent() (int, error) {
	if c.leaving == nil {
		return 0, c.writeErr
	}

	select {
	case r := <-c.leaving:
		c.leaving, c.writeErr = nil, r.err

		return r.n, r.err
	case <-c.closed:
		return 0, net.ErrClosed
	case <-c.writeDeadline.passed():
		return len(c.chunk), os.ErrDeadlineExceeded
	}
}

// failure returns err as a failed op on the connection, the way a [net.TCPConn] reports one, so that clients take it for
// the network's. io.EOF stays as it is, since callers compare it.
func (c *conn) failure(op string, err error) error {
	if err == nil || err == io.EOF { //nolint:errorlint // sshclient returns it bare, for a stream that ended
		return err
	}

	return &net.OpError{Op: op, Net: c.remote.network, Addr: c.remote, Err: err}
}

// begin runs work on p in a goroutine, and returns a channel that gets its result.
func begin(work func(p []byte) (int, error), p []byte) chan result {
	done := make(chan result, 1)

	go func() {
		n, err := work(p)

		done <- result{n: n, err: err}
	}()

	return done
}
