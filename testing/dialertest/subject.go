package dialertest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/dialer"
)

// subject is a backend under test. Its methods bound every call to it, so one that never answers fails the case.
type subject struct {
	backend dialer.Backend
	closed  bool

	// abandoned is whether a call to the backend, or to one of its connections, never returned.
	abandoned atomic.Bool
}

// giveUp records that a call never returned, so that the cases of nettest's still to come fail at once.
func (s *subject) giveUp() {
	s.abandoned.Store(true)
}

// closeQuietly closes conns at once, whatever errors that gives, failing t when one hasn't closed within promptReturn.
func (s *subject) closeQuietly(t *testing.T, conns ...net.Conn) {
	t.Helper()

	_, returned := within(promptReturn, func() struct{} {
		var closing sync.WaitGroup

		for _, conn := range conns {
			closing.Go(func() { _ = conn.Close() })
		}

		closing.Wait()

		return struct{}{}
	})

	if !returned {
		s.giveUp()
		assert.Fail(t, fmt.Sprintf("closing a connection didn't return within %s", promptReturn))
	}
}

// open opens the backend, on a context that ends as soon as it returns, as an app's start context does.
func (s *subject) open(t *testing.T) {
	t.Helper()

	err, returned := within(callWait, func() error {
		ctx, cancel := context.WithTimeout(t.Context(), callWait)
		defer cancel()

		return s.backend.Open(ctx)
	})

	require.True(t, returned, "opening the backend didn't return within %s", callWait)
	require.NoError(t, err, "opening the backend")
}

// close closes the backend, unless it has been closed already, naming what in a failure.
func (s *subject) close(t *testing.T, what string) {
	t.Helper()

	if s.closed {
		return
	}

	s.closed = true

	err, returned := within(callWait, func() error {
		// t's own context has ended by the time a cleanup runs.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), callWait)
		defer cancel()

		return s.backend.Close(ctx)
	})

	require.True(t, returned, "%s didn't return within %s", what, callWait)
	require.NoError(t, err, what)
}

// dial dials addr and returns what the backend did, closing the connection when the case ends, and failing t, naming
// what, when the backend doesn't return. The dial's context ends as soon as it has returned, which the connection has to
// outlive.
func (s *subject) dial(t *testing.T, network, addr, what string) (net.Conn, error) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), callWait)
	defer cancel()

	d := s.dialling(ctx, network, addr)
	r, returned := d.wait(callWait + promptReturn)

	if !returned {
		d.abandon()
		require.FailNow(t, what+" didn't return", "its context ended after %s", callWait)
	}

	if r.err == nil {
		t.Cleanup(func() { s.closeQuietly(t, r.conn) })
	}

	return r.conn, r.err
}

// connect dials l and returns both ends of the connection, once it has carried something, failing t, naming what, when
// it can't.
func (s *subject) connect(t *testing.T, l *listener, what string) (net.Conn, net.Conn) {
	t.Helper()

	near, err := s.dial(t, "tcp", l.Addr().String(), what)
	require.NoError(t, err, what)

	far, err := l.accept()
	require.NoError(t, err, "%s: no connection arrived", what)

	requireConnected(t, near, far, what)

	return near, far
}

// pair dials l for one of nettest's cases and returns both ends of the connection. Once a call hasn't returned in one
// case it fails the rest at once, since each would wait as long for the same.
func (s *subject) pair(t *testing.T, l *listener) (net.Conn, net.Conn, error) {
	t.Helper()

	if s.abandoned.Load() {
		return nil, nil, errors.New("a call to the backend never returned in an earlier case")
	}

	ctx, cancel := context.WithTimeout(t.Context(), callWait)
	defer cancel()

	d := s.dialling(ctx, "tcp", l.Addr().String())
	r, returned := d.wait(callWait + promptReturn)

	if !returned {
		d.abandon()
		s.giveUp()

		return nil, nil, fmt.Errorf("dialling the suite's server didn't return: its context ended after %s", callWait)
	}

	if r.err != nil {
		return nil, nil, fmt.Errorf("dialling the suite's server: %w", r.err)
	}

	far, err := l.accept()
	if err != nil {
		s.closeQuietly(t, r.conn)

		return nil, nil, err
	}

	return r.conn, far, nil
}

// requireConnected checks that near and far are two ends of one connection, by sending a byte from near to far.
func requireConnected(t *testing.T, near, far net.Conn, what string) {
	t.Helper()

	const sent = 'x'

	got := make([]byte, 1)

	err, returned := within(callWait, func() error {
		if _, err := near.Write([]byte{sent}); err != nil {
			return err
		}

		_, err := io.ReadFull(far, got)

		return err
	})

	require.True(t, returned, "%s: what was written never arrived", what)
	require.NoError(t, err, "%s: sending over the connection, whose dial's context has ended", what)
	require.Equal(t, []byte{sent}, got, "%s: what arrived", what)
}

// closeConn closes conn, failing t when that doesn't return.
func closeConn(t *testing.T, conn net.Conn) {
	t.Helper()

	err, returned := within(callWait, conn.Close)

	require.True(t, returned, "closing the connection didn't return within %s", callWait)
	require.NoError(t, err, "closing the connection")
}

// within returns what call does, and false when it hasn't returned by limit, leaving it running.
func within[T any](limit time.Duration, call func() T) (T, bool) {
	returned := make(chan T, 1)

	go func() { returned <- call() }()

	return receive(returned, limit)
}

// receive returns the next value c carries, and false when none has come by limit.
func receive[T any](c <-chan T, limit time.Duration) (T, bool) {
	timer := time.NewTimer(max(limit, time.Millisecond))
	defer timer.Stop()

	select {
	case v := <-c:
		return v, true
	case <-timer.C:
		var none T

		return none, false
	}
}

// dialling is a dial under way, in a goroutine of its own.
type dialling chan dialled

// dialled is what a dial returned. There's a connection to close only when err is nil: beside an error, conn can be a nil
// pointer that isn't a nil [net.Conn].
type dialled struct {
	conn net.Conn
	err  error
}

// dialling starts a dial of addr.
func (s *subject) dialling(ctx context.Context, network, addr string) dialling {
	d := make(dialling, 1)

	go func() {
		defer close(d)

		conn, err := s.backend.DialContext(ctx, network, addr)

		if conn == nil && err == nil {
			err = errors.New("the backend returned neither a connection nor an error")
		}

		d <- dialled{conn: conn, err: err}
	}()

	return d
}

// wait returns what the dial did, and false when it hasn't returned by limit.
func (d dialling) wait(limit time.Duration) (dialled, bool) {
	return receive(d, limit)
}

// requireWaiting checks that d, a dial of an address that never answers, still waits after limit.
func (s *subject) requireWaiting(t *testing.T, d dialling, limit time.Duration) {
	t.Helper()

	r, returned := d.wait(limit)

	if returned && r.err == nil {
		s.closeQuietly(t, r.conn)
	}

	require.False(t, returned, "a dial to a server that never answers returned, with the error: %v", r.err)
}

// abandon closes the connection of a dial nothing waits for any more, once the dial returns.
func (d dialling) abandon() {
	go func() {
		// A dial that was waited for has nothing more to hand over.
		if r, handed := <-d; handed && r.err == nil {
			_ = r.conn.Close()
		}
	}()
}

// listener is a server of the suite's on 127.0.0.1, which hands over the connections it accepts.
type listener struct {
	net.Listener

	arrived chan net.Conn
}

// listen returns a listener that closes, with every connection it accepted, when the case ends.
func listen(t *testing.T) *listener {
	t.Helper()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err, "listening for the backend's connections")

	l := &listener{Listener: ln, arrived: make(chan net.Conn, callers)}

	var (
		accepting sync.WaitGroup
		conns     []net.Conn
	)

	accepting.Go(func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}

			conns = append(conns, conn)

			l.arrived <- conn
		}
	})

	t.Cleanup(func() {
		_ = ln.Close()

		// Whatever nothing took is taken here, so accepting can't be held up by it.
		go func() {
			for range l.arrived {
			}
		}()

		accepting.Wait()
		close(l.arrived)

		for _, conn := range conns {
			_ = conn.Close()
		}
	})

	return l
}

// accept returns the next connection that arrives.
func (l *listener) accept() (net.Conn, error) {
	conn, arrived := receive(l.arrived, callWait)

	if !arrived {
		return nil, fmt.Errorf("no connection arrived within %s", callWait)
	}

	return conn, nil
}

// refused returns an address on 127.0.0.1 that nothing listens on.
func refused(t *testing.T) string {
	t.Helper()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err, "finding an address nothing listens on")
	require.NoError(t, ln.Close())

	return ln.Addr().String()
}
