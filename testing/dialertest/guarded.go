package dialertest

import (
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// guarded is a backend's connection as the suite hands it to nettest, which calls it with no limit of its own. Every call
// to it returns once the suite has given up, whether or not the backend's has.
type guarded struct {
	conn net.Conn

	gaveUp chan struct{}

	// stuck is called for a call that was still waiting when the suite gave up.
	stuck func()
}

// called is what a read or a write returned.
type called struct {
	n   int
	err error
}

// Read reads from the connection, into b itself, so the race detector sees a backend that uses b afterwards.
func (g *guarded) Read(b []byte) (int, error) {
	return g.transfer(func() (int, error) { return g.conn.Read(b) })
}

// Write writes to the connection, from b itself, as Read reads into it.
func (g *guarded) Write(b []byte) (int, error) {
	return g.transfer(func() (int, error) { return g.conn.Write(b) })
}

// Close closes the connection.
func (g *guarded) Close() error {
	return g.change(g.conn.Close)
}

// LocalAddr returns the connection's local address, and nil once the suite has given up on it.
func (g *guarded) LocalAddr() net.Addr {
	addr, _ := guardedCall(g, g.conn.LocalAddr)

	return addr
}

// RemoteAddr returns the connection's remote address, and nil once the suite has given up on it.
func (g *guarded) RemoteAddr() net.Addr {
	addr, _ := guardedCall(g, g.conn.RemoteAddr)

	return addr
}

// SetDeadline sets both of the connection's deadlines.
func (g *guarded) SetDeadline(at time.Time) error {
	return g.change(func() error { return g.conn.SetDeadline(at) })
}

// SetReadDeadline sets the connection's read deadline.
func (g *guarded) SetReadDeadline(at time.Time) error {
	return g.change(func() error { return g.conn.SetReadDeadline(at) })
}

// SetWriteDeadline sets the connection's write deadline.
func (g *guarded) SetWriteDeadline(at time.Time) error {
	return g.change(func() error { return g.conn.SetWriteDeadline(at) })
}

// transfer makes a read or a write.
func (g *guarded) transfer(do func() (int, error)) (int, error) {
	r, returned := guardedCall(g, func() called {
		n, err := do()

		return called{n: n, err: err}
	})

	if !returned {
		return 0, errGaveUp()
	}

	return r.n, r.err
}

// change makes a call that returns an error alone.
func (g *guarded) change(do func() error) error {
	err, returned := guardedCall(g, do)

	if !returned {
		return errGaveUp()
	}

	return err
}

// errGaveUp is what a call returns once the suite has given up on it.
func errGaveUp() error {
	return fmt.Errorf("the suite gave up on the connection after %s", stuckAfter)
}

// guardedCall makes a call to g's connection in a goroutine of its own and returns what it does, and false once the suite
// has given up on it, leaving it running.
func guardedCall[T any](g *guarded, do func() T) (T, bool) {
	returned := make(chan T, 1)

	go func() { returned <- do() }()

	select {
	case v := <-returned:
		return v, true
	case <-g.gaveUp:
	}

	// It may have returned just as the suite gave up.
	v, done := receive(returned, 0)

	if !done {
		g.stuck()
	}

	return v, done
}

// guard returns near for nettest, and what ends its case: closing both ends, near within a limit. A case that's still
// going after stuckAfter fails, and is ended by closing near, giving up on whatever that leaves waiting, and closing far.
func (s *subject) guard(t *testing.T, near, far net.Conn) (net.Conn, func()) {
	t.Helper()

	g := &guarded{conn: near, gaveUp: make(chan struct{}), stuck: s.giveUp}

	var once sync.Once

	// Once its connections close, a case that was stuck can pass, so the suite fails it itself. It does that inside once,
	// so a case can't end, and t with it, while it does.
	timer := time.AfterFunc(stuckAfter, func() {
		once.Do(func() {
			assert.Fail(t, fmt.Sprintf("a case of nettest's was still waiting after %s", stuckAfter),
				"the suite closed its connections to end it")
			s.closeQuietly(t, near)
			time.Sleep(settle)
			close(g.gaveUp)

			// nettest reports from goroutines it doesn't wait for, and a case can end as soon as far closes, so what near
			// had waiting gets its time to report before that.
			time.Sleep(settle)

			_ = far.Close()
		})
	})

	return g, func() {
		timer.Stop()
		once.Do(func() {
			s.closeQuietly(t, near)

			_ = far.Close()
		})
	}
}
