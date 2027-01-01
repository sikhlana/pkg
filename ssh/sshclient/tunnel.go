package sshclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"syscall"
)

// maxChunk is how much of a write is handed to x/crypto at once, in bytes, which is what it puts in one packet.
const maxChunk = 32 << 10

// tunnel is a connection opened through a client's server. x/crypto ends its streams with a bare io.EOF whether the
// other side ended them or the client did, so a tunnel asks which it was: data that was cut short would otherwise look
// complete.
type tunnel struct {
	net.Conn

	client *Client

	// shut is set by the tunnel's own caller closing it, which then ends life. So does the end of the client.
	shut atomic.Bool
	life context.Context
	end  context.CancelFunc

	// reading is held by the read in progress. x/crypto wakes only one of those waiting when a stream ends.
	reading chan struct{}

	// writing is held by the write in progress. x/crypto builds every packet of a stream in one buffer, so two writes at
	// once would send each other's data. It's a channel, so that a write waiting its turn ends with life.
	writing chan struct{}

	// chunk is what's being sent. The write in progress guards it.
	chunk []byte

	// halved is whether the tunnel's own caller has ended the stream to the other side. The write in progress guards it.
	halved bool

	reads, writes ending
}

// ending is why one direction of a tunnel ended. It's worked out once, since that can cost a round trip.
type ending struct {
	once sync.Once
	err  error
}

// newTunnel returns conn, opened by x/crypto, as a tunnel through client.
func newTunnel(conn net.Conn, client *Client) *tunnel {
	life, end := context.WithCancel(client.life)

	return &tunnel{
		Conn:    conn,
		client:  client,
		life:    life,
		end:     end,
		reading: make(chan struct{}, 1),
		writing: make(chan struct{}, 1),
	}
}

// Read reads from the connection, after any other read. It returns [io.EOF] only when the other side ended the stream.
func (t *tunnel) Read(p []byte) (int, error) {
	if !t.beginRead() {
		return 0, t.over()
	}

	defer func() { <-t.reading }()

	if t.shut.Load() {
		return 0, net.ErrClosed
	}

	n, err := t.Conn.Read(p)

	// What arrived counts even when x/crypto can't acknowledge it: the end comes with a later read.
	if n > 0 || err == nil {
		return n, nil
	}

	return 0, t.why(&t.reads, err)
}

// Write writes to the connection, after any other write. It fails with [syscall.EPIPE] once the other side has closed it,
// and returns as soon as its own caller does or the client ends, though the link may not be taking anything.
func (t *tunnel) Write(p []byte) (int, error) {
	if !t.beginWrite() {
		return 0, t.over()
	}

	defer t.endWrite()

	written := 0

	for len(p) > 0 {
		// x/crypto can still be sending once this has returned, when p is the caller's again, so it's given a copy.
		t.chunk = append(t.chunk[:0], p[:min(len(p), maxChunk)]...)

		n, err := await(t.life, func() (int, error) { return t.Conn.Write(t.chunk) }, nil)
		written += n

		if err != nil {
			return written, t.why(&t.writes, t.unwritable(err))
		}

		p = p[n:]
	}

	return written, nil
}

// CloseWrite ends the stream to the other side, after any write in progress. The other side can still send.
func (t *tunnel) CloseWrite() error {
	half, ok := t.Conn.(interface{ CloseWrite() error })

	if !ok {
		return errors.ErrUnsupported
	}

	if !t.beginWrite() {
		return t.over()
	}

	defer t.endWrite()

	_, err := await(t.life, func() (struct{}, error) { return struct{}{}, half.CloseWrite() }, nil)
	if err != nil {
		return t.why(&t.writes, t.unwritable(err))
	}

	t.halved = true

	return nil
}

// Close closes the connection without waiting for the other side to be told, since the link may not be taking anything.
// x/crypto fails to only when there's nothing left to close, because the other side or the client has, so that isn't an
// error. A second Close returns [net.ErrClosed].
func (t *tunnel) Close() error {
	if !t.shut.CompareAndSwap(false, true) {
		return net.ErrClosed
	}

	t.end()

	go func() { _ = t.Conn.Close() }()

	return nil
}

// beginRead waits for any other read to end or life to, and reports whether this one may go ahead.
func (t *tunnel) beginRead() bool {
	select {
	case t.reading <- struct{}{}:
		return true
	case <-t.life.Done():
	}

	// What arrived before the client ended can still be read, and a read in progress is already there for it.
	select {
	case t.reading <- struct{}{}:
		return true
	default:
		return false
	}
}

// beginWrite waits for any other write to end, and reports whether life goes on for this one.
func (t *tunnel) beginWrite() bool {
	select {
	case t.writing <- struct{}{}:
	case <-t.life.Done():
		return false
	}

	if t.life.Err() != nil {
		t.endWrite()

		return false
	}

	return true
}

// endWrite lets the next write begin.
func (t *tunnel) endWrite() {
	<-t.writing
}

// over returns why life has ended.
func (t *tunnel) over() error {
	if t.shut.Load() {
		return net.ErrClosed
	}

	return context.Cause(t.client.life)
}

// unwritable returns what a failed write means while the client is up. x/crypto's bare io.EOF would pass for the end of
// what a copy was reading, and so for success.
func (t *tunnel) unwritable(err error) error {
	switch {
	case err != io.EOF: //nolint:errorlint // x/crypto returns it bare.
		return err
	case t.halved:
		return fmt.Errorf("writing after CloseWrite: %w", syscall.EPIPE)
	default:
		return fmt.Errorf("the other side closed the connection: %w", syscall.EPIPE)
	}
}

// why returns why a direction ended: err, once the server has shown that the client is still up, or what ended the
// client. It doesn't wait for the server once the tunnel's caller has closed it, which is then why, whatever the server
// says: x/crypto ends a write that's blocked in the same way for either side.
func (t *tunnel) why(e *ending, err error) error {
	e.once.Do(func() {
		if t.life.Err() != nil || !t.client.answers(t.life.Done()) || t.shut.Load() {
			err = t.over()
		}

		e.err = err
	})

	return e.err
}
