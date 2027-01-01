package redisclient

import (
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	// checkAfter is how long a connection has to have been idle to be worth checking.
	checkAfter = time.Second

	// checkWait is how long a check waits for something to read, which a good connection seldom has. What the server did
	// while the connection was idle has arrived already.
	checkWait = 5 * time.Millisecond

	// pushStart is the first byte of a push, which a server speaking RESP3 can send at any time.
	pushStart = '>'
)

// checked returns conn as one go-redis can check before it reuses it from the pool, which is conn itself when it has a
// socket. go-redis asks the socket whether the server has closed the connection, and takes one that isn't a
// [syscall.Conn] for a good one. A command then finds out by failing on it, and each of go-redis's four attempts at the
// command can take another that's dead.
func checked(conn net.Conn) net.Conn {
	if _, hasSocket := conn.(syscall.Conn); hasSocket {
		return conn
	}

	return &checkedConn{Conn: conn, opened: time.Now()}
}

// checkedConn is a connection with no socket of its own, such as one that shares a tunnel, which answers go-redis's
// question by reading.
type checkedConn struct {
	net.Conn

	opened time.Time

	// used is when the last read, write or check ended, in nanoseconds since opened, which a change of the clock can't
	// move.
	used atomic.Int64

	// reading is held by the read or the check under way. go-redis checks a connection only while it's idle, but one it's
	// moving to another server can be read by then.
	reading sync.Mutex

	// kept is the start of a push that a check read, for the next read to return.
	kept []byte
}

// Read reads from the connection, beginning with what a check read.
func (c *checkedConn) Read(b []byte) (int, error) {
	c.reading.Lock()
	defer c.reading.Unlock()

	defer c.touch()

	if len(c.kept) > 0 {
		n := copy(b, c.kept)
		c.kept = c.kept[n:]

		return n, nil
	}

	return c.Conn.Read(b)
}

// Write writes to the connection.
func (c *checkedConn) Write(b []byte) (int, error) {
	defer c.touch()

	return c.Conn.Write(b)
}

// SyscallConn returns what go-redis checks the connection through.
func (c *checkedConn) SyscallConn() (syscall.RawConn, error) {
	return idleCheck{conn: c}, nil
}

// touch records that the connection was just in use.
func (c *checkedConn) touch() {
	c.used.Store(int64(time.Since(c.opened)))
}

// check returns an error when the connection has been idle for checkAfter and the server has closed it, or sent
// something that isn't a push. It may have read that, so the connection is of no use after an error. go-redis reads a
// push that's waiting with the next command's reply.
func (c *checkedConn) check() error {
	if !c.reading.TryLock() {
		return nil // what's being read isn't idle
	}

	defer c.reading.Unlock()

	if len(c.kept) > 0 || time.Since(c.opened)-time.Duration(c.used.Load()) < checkAfter {
		return nil
	}

	defer c.touch()

	if err := c.Conn.SetReadDeadline(time.Now().Add(checkWait)); err != nil {
		return fmt.Errorf("limiting the check of an idle connection: %w", err)
	}

	first := make([]byte, 1)
	n, err := c.Conn.Read(first)

	switch {
	case n > 0 && first[0] == pushStart:
		c.kept = first
	case n > 0:
		return errors.New("unexpected data on an idle connection")
	case !errors.Is(err, os.ErrDeadlineExceeded):
		// Any other timeout is a connection that was lost.
		return err
	}

	return c.Conn.SetReadDeadline(time.Time{})
}

// idleCheck stands in for the socket of a connection that has none. go-redis only reads through it.
type idleCheck struct {
	conn *checkedConn
}

// Read checks the connection. It never calls the function it's given, since there's no descriptor to call it with.
func (i idleCheck) Read(func(fd uintptr) (done bool)) error {
	return i.conn.check()
}

// Write returns an error, since there's no descriptor.
func (idleCheck) Write(func(fd uintptr) (done bool)) error {
	return errors.ErrUnsupported
}

// Control returns an error, since there's no descriptor.
func (idleCheck) Control(func(fd uintptr)) error {
	return errors.ErrUnsupported
}
