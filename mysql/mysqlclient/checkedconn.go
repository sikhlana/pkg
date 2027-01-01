package mysqlclient

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync/atomic"
	"syscall"
	"time"

	"go.saifmahmud.name/pkg/dialer"
)

const (
	// checkAfter is how long a connection has to have been idle to be worth checking, as long as pgxpool's has to be
	// before it pings one.
	checkAfter = time.Second

	// checkWait is how long a check waits for something to read, which only a connection that's no good has. What the
	// server did while the connection was idle has arrived already.
	checkWait = 5 * time.Millisecond
)

// dialFunc returns the driver's dial function for connections through d.
func dialFunc(d *dialer.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := d.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}

		return checked(conn), nil
	}
}

// checked returns conn as one the driver can check before it reuses it from the pool, which is conn itself when it has a
// socket. The driver asks the socket whether the server has closed the connection, and takes one that isn't a
// [syscall.Conn] for a good one. A query on it is then written, and fails when its answer is read, by when database/sql
// can't tell whether it ran and doesn't repeat it.
func checked(conn net.Conn) net.Conn {
	if _, hasSocket := conn.(syscall.Conn); hasSocket {
		return conn
	}

	return &checkedConn{Conn: conn, opened: time.Now()}
}

// checkedConn is a connection with no socket of its own, such as one that shares a tunnel, which answers the driver's
// question by reading. With TLS it's the connection beneath, as it is for the driver's own check, so a read that finds
// nothing leaves the TLS session as it was.
type checkedConn struct {
	net.Conn

	opened time.Time

	// used is when the last read or write ended, in nanoseconds since opened, which a change of the clock can't move.
	used atomic.Int64
}

// Read reads from the connection.
func (c *checkedConn) Read(b []byte) (int, error) {
	defer c.touch()

	return c.Conn.Read(b)
}

// Write writes to the connection.
func (c *checkedConn) Write(b []byte) (int, error) {
	defer c.touch()

	return c.Conn.Write(b)
}

// SyscallConn returns what the driver checks the connection through.
func (c *checkedConn) SyscallConn() (syscall.RawConn, error) {
	return idleCheck{conn: c}, nil
}

// touch records that the connection was just in use.
func (c *checkedConn) touch() {
	c.used.Store(int64(time.Since(c.opened)))
}

// check returns an error when the connection has been idle for checkAfter and the server has closed it, or sent
// something no query asked for. It may have read that, so the connection is of no use after an error.
func (c *checkedConn) check() error {
	if time.Since(c.opened)-time.Duration(c.used.Load()) < checkAfter {
		return nil
	}

	if err := c.Conn.SetReadDeadline(time.Now().Add(checkWait)); err != nil {
		return fmt.Errorf("limiting the check of an idle connection: %w", err)
	}

	n, err := c.Conn.Read(make([]byte, 1))

	switch {
	case n > 0:
		return errors.New("unexpected data on an idle connection")
	case errors.Is(err, os.ErrDeadlineExceeded):
		// Nothing to read is what a good connection has. Any other timeout is a connection that was lost.
		return c.Conn.SetReadDeadline(time.Time{})
	default:
		return err
	}
}

// idleCheck stands in for the socket of a connection that has none. The driver only reads through it.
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
