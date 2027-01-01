package dialertest_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/testing/dialertest"
)

// brokenEnv is set in the subprocess where TestConformanceFailsABrokenBackend runs the suite against broken backends.
const brokenEnv = "DIALERTEST_BROKEN_BACKENDS"

// rerunTimeout bounds that subprocess, under go test's own timeout.
const rerunTimeout = 5 * time.Minute

// rerunParallel is how many broken backends the suite runs against at once.
const rerunParallel = "6"

// caseLimit is the longest any case may take, however broken the backend: half of what nettest gives one of its own.
const caseLimit = 30 * time.Second

// The suite's cases, as go test names them.
const (
	caseConn        = "a_connection_keeps_net.Conn's_contract"
	caseDeadline    = "a_passed_deadline_gives_net.Conn's_error"
	caseReadClosed  = "closing_a_connection_ends_a_waiting_read"
	caseWriteClosed = "closing_a_connection_ends_a_waiting_write"
	caseAddress     = "a_connection's_remote_address_leads_back"
	caseUnopened    = "a_backend_dials_before_it's_opened"
	caseMany        = "a_slow_dial_holds_up_no_other"
	caseContext     = "a_dial_ends_with_its_context"
	caseRefused     = "a_refused_address_fails_that_dial_alone"
	caseNeverOpened = "a_backend_never_opened_closes_cleanly"
	caseClosed      = "a_closed_backend_refuses_to_dial"
)

// tally counts how often each backend the suite was given is opened and closed.
type tally struct {
	mu       sync.Mutex
	backends []*counted
}

// counted is a backend that's counted in a tally, with the connections it dialled that haven't been closed.
type counted struct {
	dialer.Backend

	opened, closed int
	conns          atomic.Int32
}

func (c *counted) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	conn, err := c.Backend.DialContext(ctx, network, addr)

	if err != nil || conn == nil {
		return conn, err
	}

	c.conns.Add(1)

	return &countedConn{Conn: conn, conns: &c.conns}, nil
}

// countedConn leaves the count of its backend's connections when it's first closed, whatever comes of that.
type countedConn struct {
	net.Conn

	conns *atomic.Int32
	once  sync.Once
}

func (c *countedConn) Close() error {
	c.once.Do(func() { c.conns.Add(-1) })

	return c.Conn.Close()
}

func (c *counted) Open(ctx context.Context) error {
	c.opened++

	return c.Backend.Open(ctx)
}

func (c *counted) Close(ctx context.Context) error {
	c.closed++

	return c.Backend.Close(ctx)
}

// add returns b counted.
func (y *tally) add(b dialer.Backend) dialer.Backend {
	y.mu.Lock()
	defer y.mu.Unlock()

	c := &counted{Backend: b}
	y.backends = append(y.backends, c)

	return c
}

// misused returns how many backends weren't closed exactly once, or were opened more than once.
func (y *tally) misused() int {
	y.mu.Lock()
	defer y.mu.Unlock()

	n := 0

	for _, c := range y.backends {
		if c.closed != 1 || c.opened > 1 {
			n++
		}
	}

	return n
}

// open returns how many connections haven't been closed.
func (y *tally) open() int {
	y.mu.Lock()
	defer y.mu.Unlock()

	n := 0

	for _, c := range y.backends {
		n += int(c.conns.Load())
	}

	return n
}

// TestConformanceOfNative isn't parallel, as nothing that runs the whole suite is: a busy machine answers a few dials a
// second, and the suite makes many at once, each of which has to be answered within its limit.
func TestConformanceOfNative(t *testing.T) {
	var given tally

	dialertest.Conformance(t, func(*testing.T) dialer.Backend { return given.add(dialer.NewNative()) })

	assert.NotEmpty(t, given.backends)
	assert.Zero(t, given.misused(), "every backend is closed once, and opened at most once")
	assert.Zero(t, given.open(), "every connection is closed")
}

// concrete is a backend that returns its helper's result as it is, so a failed dial returns a nil *ownConn, which isn't a
// nil net.Conn, beside its error.
type concrete struct{ *dialer.Native }

type ownConn struct{ net.Conn }

func (c concrete) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return c.dial(ctx, network, addr)
}

func (c concrete) dial(ctx context.Context, network, addr string) (*ownConn, error) {
	conn, err := c.Native.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}

	return &ownConn{Conn: conn}, nil
}

func TestConformanceOfABackendWithATypedNil(t *testing.T) {
	dialertest.Conformance(t, func(*testing.T) dialer.Backend { return concrete{dialer.NewNative()} })
}

func TestConformanceFailsABrokenBackend(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("re-runs the test binary; skipped under -short")
	}

	// The ones that wait the longest come first, so that none is left to run alone at the end.
	tests := []struct {
		kind     string
		fails    []string
		mayFail  []string
		mentions string
	}{
		{
			kind: "a dial that never returns",
			fails: append(nettestCases(),
				caseConn, caseDeadline, caseReadClosed, caseWriteClosed, caseAddress, caseUnopened, caseMany,
				caseContext, caseRefused, caseClosed),
			mentions: "dialling the suite's server didn't return",
		},
		{
			kind: "deadlines ignored",
			fails: []string{
				caseDeadline,
				caseConn,
				caseConn + "/FutureTimeout",
				caseConn + "/PastTimeout",
				caseConn + "/PresentTimeout",
				caseConn + "/ReadTimeout",
				caseConn + "/WriteTimeout",
			},
			// Its reads wait for deadlines only when its writes haven't come back as an echo first.
			mayFail:  []string{caseConn + "/ConcurrentMethods"},
			mentions: "a case of nettest's was still waiting after 10s",
		},
		{
			kind: "a close that never returns",
			fails: append(nettestCases(),
				caseConn, caseDeadline, caseReadClosed, caseWriteClosed, caseAddress, caseUnopened, caseMany,
				caseContext, caseRefused, caseClosed),
			mentions: "closing a connection didn't return within 1s",
		},
		{
			kind:     "a remote address that never returns",
			fails:    []string{caseConn, nettestCases()[len(nettestCases())-1], caseAddress},
			mentions: "asking for the connection's remote address didn't return within 5s",
		},
		{
			kind:  "a read that never returns",
			fails: []string{caseConn, caseConn + "/PingPong", caseDeadline, caseReadClosed},
			// The first of these is given up on, and the rest fail for that.
			mayFail:  nettestCases(),
			mentions: "a case of nettest's was still waiting after 10s",
		},
		{
			// Nettest's first two cases set no read deadline. The third is given up on, and the rest fail for that.
			kind:     "a deadline that never returns",
			fails:    append(nettestCases()[2:], caseConn, caseDeadline),
			mentions: "a case of nettest's was still waiting after 10s",
		},
		{
			kind:     "a timeout of its own for a passed deadline",
			fails:    []string{caseDeadline},
			mentions: "the error of a write whose deadline passed doesn't match os.ErrDeadlineExceeded",
		},
		{
			kind:     "a close that leaves a read waiting",
			fails:    []string{caseReadClosed},
			mentions: "a read waiting on the connection as it closed still waits",
		},
		{
			kind:     "a close that leaves a write waiting",
			fails:    []string{caseWriteClosed},
			mentions: "a write waiting on the connection as it closed still waits",
		},
		{
			kind: "a connection that ends with its dial's context",
			fails: []string{
				caseConn,
				caseDeadline,
				caseReadClosed,
				caseWriteClosed,
				caseAddress,
				caseUnopened,
				caseContext,
				caseRefused,
				caseClosed,
			},
			mayFail:  nettestCases(),
			mentions: "sending over the connection, whose dial's context has ended",
		},
		{
			kind:     "a blank address",
			fails:    []string{caseAddress},
			mentions: "dialling the connection's remote address, 0.0.0.0:0",
		},
		{
			kind:     "no dialling before opening",
			fails:    []string{caseUnopened},
			mentions: "dialling through a backend that hasn't been opened",
		},
		{
			kind:     "one dial at a time",
			fails:    []string{caseMany},
			mentions: "dialling while another dial waits for its server",
		},
		{
			kind:     "a slow dial cut short",
			fails:    []string{caseContext, caseMany},
			mentions: "a dial to a server that never answers returned",
		},
		{
			kind:     "a close that waits for the read under way",
			fails:    []string{caseReadClosed},
			mentions: "closing the connection didn't return within 5s",
		},
		{
			kind:     "a connection for an ended context",
			fails:    []string{caseContext},
			mentions: "0 connections left open",
		},
		{
			kind: "neither a connection nor an error",
			fails: append(nettestCases(),
				caseConn, caseDeadline, caseReadClosed, caseWriteClosed, caseAddress, caseUnopened, caseMany,
				caseContext, caseRefused, caseClosed),
			mentions: "the backend returned neither a connection nor an error",
		},
		{
			kind:     "a context ignored",
			fails:    []string{caseContext},
			mentions: "a dial whose context was cancelled didn't return within 1s",
		},
		{
			kind:     "another error for an ended context",
			fails:    []string{caseContext},
			mentions: "a dial whose context was cancelled fails with the context's error",
		},
		{
			kind:     "a refused address that breaks the backend",
			fails:    []string{caseRefused},
			mentions: "dialling after another address was refused",
		},
		{
			kind:     "an error from closing one never opened",
			fails:    []string{caseNeverOpened},
			mentions: "closing a backend that was never opened",
		},
		{
			kind:     "dialling after closing",
			fails:    []string{caseClosed},
			mentions: "a backend that has closed still dials",
		},
	}

	if os.Getenv(brokenEnv) != "" {
		// The case that makes many dials at once runs for one backend at a time, for the reason TestConformanceOfNative
		// isn't parallel.
		var crowd sync.Mutex

		for _, tt := range tests {
			t.Run(tt.kind, func(t *testing.T) {
				t.Parallel()

				conformBroken(t, tt.kind, &crowd)
			})
		}

		return
	}

	outs := rerunBroken(t)

	for _, tt := range tests {
		t.Run(tt.kind, func(t *testing.T) {
			t.Parallel()

			out := outs[strings.ReplaceAll(tt.kind, " ", "_")]
			failed := failures(t, out)

			require.NotEmpty(t, failed, "the suite passed a backend with %s", tt.kind)

			for name, took := range failed {
				// The first holds nettest's, which are cases of their own, and the second waits its turn.
				if name != caseConn && name != caseMany {
					assert.Less(t, took, caseLimit, "how long %s took", name)
				}
			}

			for _, name := range tt.mayFail {
				if !slices.Contains(tt.fails, name) {
					delete(failed, name)
				}
			}

			assert.ElementsMatch(t, tt.fails, slices.Collect(maps.Keys(failed)), "the cases that fail:\n%s", out)
			assert.Contains(t, out, tt.mentions)
			assert.Regexp(t, `[1-9]\d* backends given, 0 not closed once`, out)
		})
	}
}

// conformBroken runs the suite against the broken backend kind names, holding crowd during the case that makes many dials
// at once, and prints what became of the backends it was given and their connections.
func conformBroken(t *testing.T, kind string, crowd sync.Locker) {
	t.Helper()

	var given tally

	dialertest.Conformance(t, func(t *testing.T) dialer.Backend {
		b := brokenBackend(t, kind)

		// One whose dials don't get through would only keep the others waiting.
		if strings.HasSuffix(t.Name(), "/"+caseMany) && !b.deaf && !b.takesTurns {
			crowd.Lock()
			t.Cleanup(crowd.Unlock)
		}

		return given.add(b)
	})

	t.Logf("%d backends given, %d not closed once, %d connections left open", len(given.backends), given.misused(),
		given.open())
}

// nettestCases returns the names of nettest's cases in the suite.
func nettestCases() []string {
	names := []string{
		"BasicIO", "PingPong", "RacyRead", "RacyWrite", "ReadTimeout", "WriteTimeout", "PastTimeout", "PresentTimeout",
		"FutureTimeout", "CloseTimeout", "ConcurrentMethods",
	}

	for i, name := range names {
		names[i] = caseConn + "/" + name
	}

	return names
}

// rerunBroken runs TestConformanceFailsABrokenBackend in a subprocess, where it runs the suite against every broken
// backend, and returns what it printed for each, failing t when it crashes or doesn't finish within rerunTimeout.
func rerunBroken(t *testing.T) map[string]string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), rerunTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConformanceFailsABrokenBackend$", "-test.count=1",
		"-test.parallel="+rerunParallel, "-test.timeout="+rerunTimeout.String())

	cmd.Env = append(os.Environ(), brokenEnv+"=1")

	out, err := cmd.CombinedOutput()

	require.NoError(t, ctx.Err(), "the suite didn't finish within %s:\n%s", rerunTimeout, out)
	require.Error(t, err, "the suite passed every broken backend:\n%s", out)
	require.NotContains(t, string(out), "panic: ", "the suite crashed")

	// A failed test's line comes before all that it and its subtests printed, each level indented by four more spaces.
	heads := regexp.MustCompile(`(?m)^ {4}--- FAIL: TestConformanceFailsABrokenBackend/(\S+) `).
		FindAllSubmatchIndex(out, -1)

	outs := map[string]string{}

	for i, head := range heads {
		end := len(out)

		if i+1 < len(heads) {
			end = heads[i+1][0]
		}

		outs[string(out[head[2]:head[3]])] = string(out[head[0]:end])
	}

	return outs
}

// failures returns the cases that failed in what was printed for a broken backend, and how long each took.
func failures(t *testing.T, out string) map[string]time.Duration {
	t.Helper()

	failed := map[string]time.Duration{}

	for _, m := range regexp.MustCompile(`--- FAIL: TestConformanceFailsABrokenBackend/[^/\s]+/(\S+) \((\S+)\)`).
		FindAllStringSubmatch(out, -1) {
		took, err := time.ParseDuration(m[2])
		require.NoError(t, err)

		failed[m[1]] = took
	}

	return failed
}

// broken is a native backend broken in the way its fields say.
type broken struct {
	*dialer.Native

	wrap       func(net.Conn) net.Conn
	tied       bool
	needsOpen  bool
	takesTurns bool
	detached   bool
	vague      bool
	fragile    bool
	failsClose bool
	neverEnds  bool
	deaf       bool
	hasty      bool
	obliging   bool
	empty      bool

	turn  sync.Mutex
	dials atomic.Int32

	mu     sync.Mutex
	opened bool
	failed bool
}

var errBroken = errors.New("broken")

func (b *broken) Open(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.opened = true

	return b.Native.Open(ctx)
}

func (b *broken) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	b.mu.Lock()
	unusable := b.needsOpen && !b.opened || b.failed
	b.mu.Unlock()

	if unusable {
		return nil, errBroken
	}

	if b.deaf {
		select {}
	}

	if b.empty {
		return nil, nil //nolint:nilnil // it's what's broken
	}

	// The first dial of the cases it's hasty in is the one of an address that never answers.
	if b.hasty && b.dials.Add(1) == 1 {
		return nil, errBroken
	}

	if b.takesTurns {
		b.turn.Lock()
		defer b.turn.Unlock()
	}

	if b.detached {
		ctx = context.WithoutCancel(ctx)
	}

	conn, err := b.Native.DialContext(ctx, network, addr)

	switch {
	case err == nil && b.tied:
		return &tied{Conn: conn, ctx: ctx}, nil
	case err == nil && b.wrap != nil:
		return b.wrap(conn), nil
	case err != nil && b.vague && ctx.Err() != nil:
		return nil, errBroken
	case err != nil && b.obliging && ctx.Err() != nil:
		conn, _ = net.Pipe()

		return conn, nil
	case err != nil && b.fragile && ctx.Err() == nil:
		b.mu.Lock()
		b.failed = true
		b.mu.Unlock()
	}

	return conn, err
}

func (b *broken) Close(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.failsClose && !b.opened {
		return errBroken
	}

	if b.neverEnds {
		return nil
	}

	return b.Native.Close(ctx)
}

// brokenBackend returns the broken backend kind names, failing t for an unknown kind.
func brokenBackend(t *testing.T, kind string) *broken {
	t.Helper()

	b := &broken{Native: dialer.NewNative()}

	switch kind {
	case "deadlines ignored":
		b.wrap = func(c net.Conn) net.Conn { return &deadlineless{Conn: c} }
	case "a timeout of its own for a passed deadline":
		b.wrap = func(c net.Conn) net.Conn { return &renaming{Conn: c} }
	case "a close that leaves a read waiting":
		b.wrap = func(c net.Conn) net.Conn { return &lingering{Conn: c, reads: true} }
	case "a close that leaves a write waiting":
		b.wrap = func(c net.Conn) net.Conn { return &lingering{Conn: c, writes: true} }
	case "a connection that ends with its dial's context":
		b.tied = true
	case "a blank address":
		b.wrap = func(c net.Conn) net.Conn { return &blank{Conn: c} }
	case "no dialling before opening":
		b.needsOpen = true
	case "one dial at a time":
		b.takesTurns = true
	case "a slow dial cut short":
		b.hasty = strings.HasSuffix(t.Name(), "/"+caseMany) || strings.HasSuffix(t.Name(), "/"+caseContext)
	case "a deadline that never returns":
		b.wrap = func(c net.Conn) net.Conn { return &endless{Conn: c, deadline: true} }
	case "a remote address that never returns":
		b.wrap = func(c net.Conn) net.Conn { return &endless{Conn: c, addressing: true} }
	case "a connection for an ended context":
		b.obliging = true
	case "neither a connection nor an error":
		b.empty = true
	case "a dial that never returns":
		b.deaf = true
	case "a close that waits for the read under way":
		b.wrap = func(c net.Conn) net.Conn { return &polite{Conn: c, turn: make(chan struct{}, 1)} }
	case "a close that never returns":
		b.wrap = func(c net.Conn) net.Conn { return &endless{Conn: c, closing: true} }
	case "a read that never returns":
		b.wrap = func(c net.Conn) net.Conn { return &endless{Conn: c, reading: true} }
	case "a context ignored":
		b.detached = true
	case "another error for an ended context":
		b.vague = true
	case "a refused address that breaks the backend":
		b.fragile = true
	case "an error from closing one never opened":
		b.failsClose = true
	case "dialling after closing":
		b.neverEnds = true
	default:
		require.FailNow(t, "unknown broken backend", kind)
	}

	return b
}

// deadlineless accepts deadlines and ignores them.
type deadlineless struct{ net.Conn }

func (*deadlineless) SetDeadline(time.Time) error { return nil }

func (*deadlineless) SetReadDeadline(time.Time) error { return nil }

func (*deadlineless) SetWriteDeadline(time.Time) error { return nil }

// renaming reports a passed deadline as a timeout of its own, which callers that look for [net.Conn]'s don't recognise.
type renaming struct{ net.Conn }

func (c *renaming) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)

	return n, renamed(err)
}

func (c *renaming) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)

	return n, renamed(err)
}

// renamed returns err, or ownTimeoutError in place of a passed deadline's.
func renamed(err error) error {
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return ownTimeoutError{}
	}

	return err
}

// ownTimeoutError is a [net.Error] that reports a timeout.
type ownTimeoutError struct{}

func (ownTimeoutError) Error() string { return "took too long" }

func (ownTimeoutError) Timeout() bool { return true }

func (ownTimeoutError) Temporary() bool { return true }

// tied reads and writes only until the context it was dialled with ends.
type tied struct {
	net.Conn

	ctx context.Context
}

func (c *tied) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}

	return c.Conn.Read(b)
}

func (c *tied) Write(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}

	return c.Conn.Write(b)
}

// blank reports no address.
type blank struct{ net.Conn }

func (*blank) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.IPv4zero} }

// polite closes only once the read under way has returned.
type polite struct {
	net.Conn

	turn chan struct{}
}

func (p *polite) Read(b []byte) (int, error) {
	p.turn <- struct{}{}
	defer func() { <-p.turn }()

	return p.Conn.Read(b)
}

func (p *polite) Close() error {
	p.turn <- struct{}{}
	defer func() { <-p.turn }()

	return p.Conn.Close()
}

// endless never returns from a read, from closing, from setting a read deadline, or from giving its remote address.
type endless struct {
	net.Conn

	reading, closing, deadline, addressing bool
}

func (e *endless) RemoteAddr() net.Addr {
	if e.addressing {
		select {}
	}

	return e.Conn.RemoteAddr()
}

func (e *endless) SetReadDeadline(at time.Time) error {
	if e.deadline {
		select {}
	}

	return e.Conn.SetReadDeadline(at)
}

func (e *endless) Read(b []byte) (int, error) {
	if e.reading {
		select {}
	}

	return e.Conn.Read(b)
}

func (e *endless) Close() error {
	if e.closing {
		select {}
	}

	return e.Conn.Close()
}

// lingering puts off closing until the reads, or the writes, under way have returned by themselves.
type lingering struct {
	net.Conn

	reads, writes bool

	mu      sync.Mutex
	waiting int
	closed  bool
}

func (l *lingering) Read(b []byte) (int, error) {
	if !l.reads {
		return l.Conn.Read(b)
	}

	return l.during(func() (int, error) { return l.Conn.Read(b) })
}

func (l *lingering) Write(b []byte) (int, error) {
	if !l.writes {
		return l.Conn.Write(b)
	}

	return l.during(func() (int, error) { return l.Conn.Write(b) })
}

// during runs call, which closing doesn't end, and closes the connection after it when closing was put off.
func (l *lingering) during(call func() (int, error)) (int, error) {
	l.mu.Lock()

	if l.closed {
		l.mu.Unlock()

		return 0, fmt.Errorf("lingering: %w", net.ErrClosed)
	}

	l.waiting++
	l.mu.Unlock()

	n, err := call()

	l.mu.Lock()
	defer l.mu.Unlock()

	l.waiting--

	if l.closed && l.waiting == 0 {
		_ = l.Conn.Close()
	}

	return n, err
}

func (l *lingering) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.closed = true

	if l.waiting > 0 {
		return nil
	}

	return l.Conn.Close()
}
