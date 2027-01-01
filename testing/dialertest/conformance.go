package dialertest

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/net/nettest"

	"go.saifmahmud.name/pkg/dialer"
)

const (
	// callWait bounds every call the suite makes to a backend, and every wait for a connection to arrive.
	callWait = 5 * time.Second

	// promptReturn is how soon a call returns once what it waits for has ended.
	promptReturn = time.Second

	// stuckAfter is how long one of nettest's cases may take before the suite closes its connections. nettest itself
	// gives each a minute.
	stuckAfter = 10 * time.Second

	// settle is how long the suite gives a call to begin to wait, which nothing outside the backend can see, and how far
	// ahead it sets a deadline.
	settle = 100 * time.Millisecond

	// callers is how many dials the suite makes at once.
	callers = 16
)

// conformanceCase is one case of the contract, run as a subtest under its name on a backend of its own.
type conformanceCase struct {
	name string
	run  func(t *testing.T, s *subject)
}

// cases returns the contract [Conformance] checks, in the order it runs it.
func cases() []conformanceCase {
	return []conformanceCase{
		{"a connection keeps net.Conn's contract", connKeepsContract},
		{"a passed deadline gives net.Conn's error", deadlineGivesError},
		{"closing a connection ends a waiting read", closingEndsRead},
		{"closing a connection ends a waiting write", closingEndsWrite},
		{"a connection's remote address leads back", remoteAddressLeadsBack},
		{"a backend dials before it's opened", dialsUnopened},
		{"a slow dial holds up no other", slowDialHoldsUpNoOther},
		{"a dial ends with its context", dialEndsWithContext},
		{"a refused address fails that dial alone", refusalFailsAlone},
		{"a backend never opened closes cleanly", neverOpenedCloses},
		{"a closed backend refuses to dial", closedRefuses},
	}
}

// Conformance runs dialer's [dialer.Backend] contract against the backends newBackend returns, as subtests of t, one
// per case, so a failure names the case it broke:
//
//   - a connection keeps [net.Conn]'s contract: deadlines in the past, the present and the future, and reads, writes
//     and closing at once, as [nettest.TestConn] checks them, each in a subtest of its own;
//   - a read, and a write, that waits until its deadline passes fails with an error that matches
//     [os.ErrDeadlineExceeded] and whose Timeout method reports true;
//   - a connection outlives the context it was dialled with, which every case ends as soon as the dial returns;
//   - closing a connection ends a read, and a write, that waits on it, within a second;
//   - a connection's remote address, dialled through the same backend, reaches the same server;
//   - a backend dials before it's opened, and goes on dialling after;
//   - a dial that waits for its server holds up none of the others made meanwhile;
//   - a dial returns within a second of its context ending, with an error matching the context's, and the next works;
//   - an address that's refused fails that dial, and the next works;
//   - a backend that was never opened closes without an error;
//   - a backend that has closed refuses to dial.
//
// Each subtest calls newBackend with its own [testing.T] and closes the backend it returns, once, when it ends, whether
// it passed or failed. newBackend must return a new backend each time, not opened, that reaches 127.0.0.1 of the test
// process, where the suite listens: one over a server or a proxy the test runs in its own process does.
//
// A dial that fails may return any nil for its connection, a nil pointer of the backend's own type included: the suite
// looks at the error first.
//
// A backend that never answers fails the case rather than hanging it, even when a call to it or to one of its connections
// never returns. The suite waits 5s for a call, or a second for one that closes a connection as a case ends, and closes
// the connections of a case of nettest's that's still going after 10s. Once a call hasn't returned, the cases of nettest's
// still to come fail at once. Subtests run one after another and finish before Conformance returns. Run the suite under
// the race detector, as nettest's cases for calls made at once are meant to be.
//
// The two cases with a dial that waits need an address that never answers, which the suite has on Unix alone: elsewhere
// they're skipped.
func Conformance(t *testing.T, newBackend func(t *testing.T) dialer.Backend) {
	t.Helper()

	for _, c := range cases() {
		t.Run(c.name, func(t *testing.T) {
			s := &subject{backend: newBackend(t)}

			t.Cleanup(func() { s.close(t, "closing the backend") })

			c.run(t, s)
		})
	}
}

// connKeepsContract runs nettest's cases over connections the backend dialled.
func connKeepsContract(t *testing.T, s *subject) {
	s.open(t)

	l := listen(t)

	nettest.TestConn(t, func() (net.Conn, net.Conn, func(), error) {
		near, far, err := s.pair(t, l)
		if err != nil {
			return nil, nil, nil, err
		}

		guarded, end := s.guard(t, near, far)

		return guarded, far, end, nil
	})
}

// deadlineGivesError checks that a read and a write whose deadline passes each fail as [net.Conn] says. Nettest looks
// only at the error's Timeout method, which reports true for a connection that was lost to a keep-alive as well, so
// callers tell a passed deadline by [os.ErrDeadlineExceeded].
func deadlineGivesError(t *testing.T, s *subject) {
	s.open(t)

	near, _ := s.connect(t, listen(t), "dialling the suite's server")

	readErr := passDeadline("a read", near.SetReadDeadline, func() error {
		_, err := near.Read(make([]byte, 1))

		return err
	})

	writeErr := passDeadline("a write", near.SetWriteDeadline, func() error {
		chunk := make([]byte, 32<<10)

		// The server reads nothing, so one of these has to wait, unless the deadline has passed by then.
		for {
			if _, err := near.Write(chunk); err != nil {
				return err
			}
		}
	})

	require.NoError(t, errors.Join(readErr, writeErr), "calls whose deadline passes")
}

// passDeadline makes call, which waits for nothing but the deadline set gives it, and returns what's wrong with the error
// it fails with, naming what. However slow the machine, that error is the same: a deadline that has passed already fails
// a call as one that passes during it does.
func passDeadline(what string, set func(time.Time) error, call func() error) error {
	err, returned := within(callWait, func() error {
		if err := set(time.Now().Add(settle)); err != nil {
			return fmt.Errorf("setting the deadline: %w", err)
		}

		return call()
	})

	switch {
	case !returned:
		return fmt.Errorf("%s whose deadline passed didn't return within %s", what, callWait)
	case !errors.Is(err, os.ErrDeadlineExceeded):
		return fmt.Errorf("the error of %s whose deadline passed doesn't match os.ErrDeadlineExceeded: %w", what, err)
	case !os.IsTimeout(err):
		return fmt.Errorf("the error of %s whose deadline passed doesn't report a timeout: %w", what, err)
	default:
		return nil
	}
}

// closingEndsRead checks that a read waiting on a quiet connection returns once the connection closes.
func closingEndsRead(t *testing.T, s *subject) {
	s.open(t)

	near, _ := s.connect(t, listen(t), "dialling the suite's server")
	returned := make(chan error, 1)

	go func() {
		_, err := near.Read(make([]byte, 1))

		returned <- err
	}()

	time.Sleep(settle)

	select {
	case err := <-returned:
		require.FailNow(t, "a read on a connection with nothing to read returned", "its error: %v", err)
	default:
	}

	closeConn(t, near)
	requireEnded(t, returned, "a read")
}

// closingEndsWrite checks that a write waiting for a server that reads nothing returns once the connection closes.
func closingEndsWrite(t *testing.T, s *subject) {
	s.open(t)

	near, _ := s.connect(t, listen(t), "dialling the suite's server")
	returned := make(chan error, 1)

	var written atomic.Int64

	go func() {
		chunk := make([]byte, 32<<10)

		for {
			n, err := near.Write(chunk)
			written.Add(int64(n))

			if err != nil {
				returned <- err

				return
			}
		}
	}()

	last := int64(-1)

	require.Eventually(t, func() bool {
		now := written.Load()
		stopped := now == last
		last = now

		return stopped
	}, callWait, settle, "writing to a server that reads nothing never has to wait")

	select {
	case err := <-returned:
		require.NoError(t, err, "writing to a server that reads nothing")
	default:
	}

	closeConn(t, near)
	requireEnded(t, returned, "a write")
}

// requireEnded checks that the call returned reports on ends, with an error, now that its connection has closed.
func requireEnded(t *testing.T, returned <-chan error, call string) {
	t.Helper()

	err, ended := receive(returned, promptReturn)

	require.True(t, ended, "%s waiting on the connection as it closed still waits after %s", call, promptReturn)
	require.Error(t, err, "%s waiting on the connection as it closed returns an error", call)
}

// remoteAddressLeadsBack checks that dialling a connection's remote address reaches the server it's connected to.
func remoteAddressLeadsBack(t *testing.T, s *subject) {
	s.open(t)

	l := listen(t)
	first, _ := s.connect(t, l, "dialling the suite's server")
	addr, returned := within(callWait, first.RemoteAddr)

	require.True(t, returned, "asking for the connection's remote address didn't return within %s", callWait)
	require.NotNil(t, addr, "the connection's remote address")

	what := "dialling the connection's remote address, " + addr.String()
	near, err := s.dial(t, addr.Network(), addr.String(), what)
	require.NoError(t, err, what)

	far, err := l.accept()
	require.NoError(t, err, "%s: it reached another server", what)

	requireConnected(t, near, far, what)
}

// dialsUnopened checks that a backend dials before it's opened, and after.
func dialsUnopened(t *testing.T, s *subject) {
	l := listen(t)

	s.connect(t, l, "dialling through a backend that hasn't been opened")
	s.open(t)
	s.connect(t, l, "dialling through a backend that was opened after it had dialled")
}

// slowDialHoldsUpNoOther checks that many dials made at once get through while one more waits for its server.
func slowDialHoldsUpNoOther(t *testing.T, s *subject) {
	stalled := stall(t)
	l := listen(t)

	s.open(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	slow := s.dialling(ctx, "tcp", stalled)
	defer slow.abandon()

	s.requireWaiting(t, slow, settle)

	dialCtx, cancelDials := context.WithTimeout(t.Context(), callWait)
	defer cancelDials()

	dials := make([]dialling, callers)

	for i := range dials {
		dials[i] = s.dialling(dialCtx, "tcp", l.Addr().String())
	}

	// One limit for them all, since a backend that ignores contexts would otherwise take this long for each.
	deadline := time.Now().Add(callWait + promptReturn)

	var (
		errs  []error
		conns []net.Conn
	)

	for _, d := range dials {
		r, returned := d.wait(time.Until(deadline))

		switch {
		case !returned:
			d.abandon()

			errs = append(errs, errors.New("a dial didn't return with its context"))
		case r.err != nil:
			errs = append(errs, r.err)
		default:
			conns = append(conns, r.conn)
		}
	}

	s.closeQuietly(t, conns...)
	require.NoError(t, errors.Join(errs...), "dialling while another dial waits for its server")
	s.requireWaiting(t, slow, 0)
}

// dialEndsWithContext checks that a dial waiting for its server returns when its context ends, and harms no later one.
func dialEndsWithContext(t *testing.T, s *subject) {
	stalled := stall(t)

	s.open(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	d := s.dialling(ctx, "tcp", stalled)
	defer d.abandon()

	s.requireWaiting(t, d, settle)
	cancel()

	r, returned := d.wait(promptReturn)

	if !returned {
		require.FailNow(t, fmt.Sprintf("a dial whose context was cancelled didn't return within %s", promptReturn))
	}

	// A backend that connects all the same fails the case, which still has the connection to close.
	if r.err == nil {
		s.closeQuietly(t, r.conn)
	}

	require.ErrorIs(t, r.err, context.Canceled, "a dial whose context was cancelled fails with the context's error")
	require.Nil(t, r.conn, "a dial that failed returns no connection")

	s.connect(t, listen(t), "dialling after another dial was cancelled")
}

// refusalFailsAlone checks that an address nothing listens on fails its own dial, and harms no later one.
func refusalFailsAlone(t *testing.T, s *subject) {
	s.open(t)

	_, err := s.dial(t, "tcp", refused(t), "dialling an address nothing listens on")
	require.Error(t, err, "dialling an address nothing listens on")

	s.connect(t, listen(t), "dialling after another address was refused")
}

// neverOpenedCloses checks that a backend that was only built closes without an error.
func neverOpenedCloses(t *testing.T, s *subject) {
	s.close(t, "closing a backend that was never opened")
}

// closedRefuses checks that a backend dials nothing once it has closed.
func closedRefuses(t *testing.T, s *subject) {
	l := listen(t)

	s.open(t)
	s.connect(t, l, "dialling the suite's server")
	s.close(t, "closing the backend")

	conn, err := s.dial(t, "tcp", l.Addr().String(), "dialling through a backend that has closed")
	require.Error(t, err, "a backend that has closed still dials")
	require.Nil(t, conn, "a dial that failed returns no connection")
}
