package sshclient_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"go.saifmahmud.name/pkg/ssh/sshclient"
)

// keepAlive is a short keepalive interval, for connections that are about to go silent.
const keepAlive = 500 * time.Millisecond

// waitFor returns what client's Wait does, failing the test when it doesn't return.
func waitFor(t *testing.T, client *sshclient.Client) error {
	t.Helper()

	ended := make(chan error, 1)

	go func() { ended <- client.Wait() }()

	select {
	case err := <-ended:
		return err
	case <-time.After(eventually):
		require.FailNow(t, "the client hasn't ended")

		return nil
	}
}

// requireUp requires that client hasn't ended and still opens connections, to a listener of the test's own.
func requireUp(t *testing.T, client *sshclient.Client) {
	t.Helper()

	conn, err := client.DialContext(t.Context(), "tcp", greeter(t))
	require.NoError(t, err)

	defer conn.Close()

	assert.Equal(t, "hello", read(t, conn))
}

// dial opens a connection through client in a goroutine, closes it, and returns a channel that gets the error.
func dial(ctx context.Context, client *sshclient.Client, addr string) <-chan error {
	opened := make(chan error, 1)

	go func() {
		conn, err := client.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
		}

		opened <- err
	}()

	return opened
}

// greeter returns the address of a listener that says hello to each connection and closes it.
func greeter(t *testing.T) string {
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

			_, _ = conn.Write([]byte("hello"))
			_ = conn.Close()
		}
	}()

	return l.Addr().String()
}

// read reads r to its end.
func read(t *testing.T, r io.Reader) string {
	t.Helper()

	b, err := io.ReadAll(r)
	require.NoError(t, err)

	return string(b)
}

func TestAServerThatStopsAnsweringIsNoticed(t *testing.T) {
	t.Parallel()

	var records logs

	s := startServer(t, serverOptions{})
	spec := s.spec(t)
	spec.KeepAliveInterval = keepAlive

	client, err := sshclient.NewProvider(sshclient.ProviderParams{Logger: records.logger()})(
		t.Context(), spec, sshclient.WithName("bastion"),
	)
	require.NoError(t, err)

	s.answers.shut()

	silent := time.Now()

	require.ErrorIs(t, waitFor(t, client), sshclient.ErrConnectionLost)
	assert.Less(t, time.Since(silent), 2*keepAlive+prompt)

	lost := records.warnings(t, "ssh connection lost")
	require.Len(t, lost, 1)
	assert.Equal(t, "bastion", lost[0]["client"])
	assert.Equal(t, s.addr, lost[0]["addr"])

	_, err = client.DialContext(t.Context(), "tcp", greeter(t))
	require.ErrorIs(t, err, sshclient.ErrConnectionLost)
	require.NoError(t, client.Close())
	require.ErrorIs(t, client.Wait(), sshclient.ErrConnectionLost, "closing doesn't change why it ended")

	s.answers.open()
	requireNoConnection(t, s)
}

func TestAnIdleConnectionStaysOpen(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	spec := s.spec(t)
	spec.KeepAliveInterval = time.Second // long enough for a busy machine to answer within

	client := connect(t, spec)

	s.awaitStep(t, stepKeepAlive, 4)
	requireUp(t, client)
}

func TestAKeepaliveBehindAnotherHasItsWholeInterval(t *testing.T) {
	t.Parallel()

	const interval = 4 * time.Second // leaves a busy machine more than a second to spare

	s := startServer(t, serverOptions{keepaliveDelay: interval * 7 / 10})
	spec := s.spec(t)
	spec.KeepAliveInterval = interval

	client := connect(t, spec)
	connected := time.Now()

	// The command's check goes just before the client's own keepalive, which is answered only after it.
	time.Sleep(interval * 9 / 10)
	require.NoError(t, client.Run(t.Context(), []string{"true"}, sshclient.WithStdout(io.Discard)))

	time.Sleep(time.Until(connected.Add(interval * 5 / 2)))
	requireUp(t, client)
}

// farConn is a connection with a long way to go: what's sent to it arrives late, though no slower for being more.
type farConn struct {
	net.Conn

	delay   *atomic.Int64
	arrived chan arrival
	unread  []byte
}

// arrival is what a read from a connection returned, and when.
type arrival struct {
	data []byte
	err  error
	at   time.Time
}

// newFarConn returns conn with whatever delay holds at the time.
func newFarConn(conn net.Conn, delay *atomic.Int64) *farConn {
	c := &farConn{Conn: conn, delay: delay, arrived: make(chan arrival, 1024)}

	go func() {
		defer close(c.arrived)

		for {
			p := make([]byte, 32<<10)
			n, err := conn.Read(p)

			c.arrived <- arrival{data: p[:n], err: err, at: time.Now()}

			if err != nil {
				return
			}
		}
	}()

	return c
}

// Read returns what has had time to arrive.
func (c *farConn) Read(p []byte) (int, error) {
	if len(c.unread) == 0 {
		next, ok := <-c.arrived

		if !ok {
			return 0, net.ErrClosed
		}

		time.Sleep(time.Until(next.at.Add(time.Duration(c.delay.Load()))))

		if next.err != nil {
			return 0, next.err
		}

		c.unread = next.data
	}

	n := copy(p, c.unread)
	c.unread = c.unread[n:]

	return n, nil
}

// pausedEnv holds, for the process TestAPausedProcessKeepsItsConnection starts, the server's address and the paths of
// its user's key and known hosts file.
const pausedEnv = "SSHCLIENT_TEST_PAUSED"

func TestAPausedProcessKeepsItsConnection(t *testing.T) {
	if given := os.Getenv(pausedEnv); given != "" {
		runPaused(t, strings.Split(given, "|"))

		return
	}

	t.Parallel()

	s := startServer(t, serverOptions{})
	spec := s.spec(t)

	// Only this process is paused, since every other test runs in the parent.
	cmd := exec.Command(os.Args[0], "-test.run=^TestAPausedProcessKeepsItsConnection$")

	cmd.Env = append(os.Environ(), pausedEnv+"="+strings.Join([]string{
		s.addr, writeFile(t, "key", string(encode(t, s.user, ""))), spec.Config.KnownHostsFile,
	}, "|"))
	cmd.Stderr = os.Stderr

	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)

	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())

	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	lines := bufio.NewScanner(stdout)
	require.True(t, lines.Scan())
	require.Equal(t, "connected", lines.Text())

	// Paused from before the first keepalive is due until just before the third would have been, a ticker catches up with
	// one tick at once and the next soon after, sooner than the answer can be here.
	connected := time.Now()

	time.Sleep(pausedInterval / 2)
	require.NoError(t, cmd.Process.Signal(syscall.SIGSTOP))
	time.Sleep(time.Until(connected.Add(pausedInterval * 28 / 10)))
	require.NoError(t, cmd.Process.Signal(syscall.SIGCONT))
	time.Sleep(pausedInterval)

	_, err = io.WriteString(stdin, "check\n")
	require.NoError(t, err)
	require.True(t, lines.Scan())
	assert.Equal(t, "up", lines.Text())
}

// pausedInterval is the keepalive interval of the process that's paused. Its answers take half of it.
const pausedInterval = 2 * time.Second

// runPaused connects as given says, reports it, and reports whether the client is still up once it's asked.
func runPaused(t *testing.T, given []string) {
	t.Helper()

	var delay atomic.Int64

	client := connect(t, sshclient.Spec{
		Config: sshclient.Config{
			Addrs: given[:1], User: "deploy", Key: fileValue[[]byte](t, given[1]), KnownHostsFile: given[2],
		},
		KeepAliveInterval: pausedInterval,
	}, sshclient.WithDialContext(func(ctx context.Context, network, addr string) (net.Conn, error) {
		var d net.Dialer

		conn, err := d.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}

		return newFarConn(conn, &delay), nil
	}))

	delay.Store(int64(pausedInterval / 2))

	_, _ = fmt.Fprintln(os.Stdout, "connected")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')

	if err := client.Run(t.Context(), []string{"true"}); err != nil {
		_, _ = fmt.Fprintln(os.Stdout, err)

		return
	}

	_, _ = fmt.Fprintln(os.Stdout, "up")
}

func TestTheServerEndingTheConnection(t *testing.T) {
	t.Parallel()

	var records logs

	s := startServer(t, serverOptions{})

	client, err := sshclient.NewProvider(sshclient.ProviderParams{Logger: records.logger()})(t.Context(), s.spec(t))
	require.NoError(t, err)

	s.drop()

	err = waitFor(t, client)
	require.ErrorIs(t, err, sshclient.ErrConnectionLost)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF, "with the cause")

	// The server accepts connections again, and the client makes none.
	_, err = client.DialContext(t.Context(), "tcp", greeter(t))
	require.ErrorIs(t, err, sshclient.ErrConnectionLost)

	accepted, _ := s.connections()
	assert.Equal(t, 1, accepted)

	require.NoError(t, client.Close())
	require.NoError(t, client.Close())
	require.ErrorIs(t, client.Wait(), sshclient.ErrConnectionLost)
	assert.Empty(t, records.String(), "whoever holds the client is told, so nothing is logged")
}

func TestALostClientNeverLooksLikeANormalEnd(t *testing.T) {
	t.Parallel()

	// A loop that stops at io.EOF would take what it got for the whole.
	for name, tt := range map[string]struct {
		through bool
		drop    func(outer, inner *server)
	}{
		"dropped by its server": {drop: func(_, inner *server) { inner.drop() }},
		"through another, dropped by its server": {
			through: true,
			drop:    func(_, inner *server) { inner.drop() },
		},
		"through another, whose server drops that": {
			through: true,
			drop:    func(outer, _ *server) { outer.drop() },
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			outer, inner := startServer(t, serverOptions{}), startServer(t, serverOptions{})

			var opts []sshclient.Option

			if tt.through {
				opts = append(opts, sshclient.WithDialContext(connect(t, outer.spec(t)).DialContext))
			}

			client := connect(t, inner.spec(t), opts...)
			conn := tunnelTo(t, client, listen(t, says(t, "half")))
			ran := background(t.Context(), client, []string{"sleep", "600"})

			inner.awaitStep(t, stepExec, 1)

			_, err := io.ReadFull(conn, make([]byte, len("half")))
			require.NoError(t, err)

			tt.drop(outer, inner)

			failures := map[string]error{"a command that was running": inTheEnd(t, ran), "waiting": waitFor(t, client)}
			_, failures["reading"] = conn.Read(make([]byte, 1))
			_, failures["writing"] = conn.Write([]byte("more"))
			_, failures["opening a connection"] = client.DialContext(t.Context(), "tcp", "127.0.0.1:1")
			failures["a later command"] = client.Run(t.Context(), []string{"true"})

			for what, failure := range failures {
				require.ErrorIs(t, failure, sshclient.ErrConnectionLost, what)
				require.NotErrorIs(t, failure, io.EOF, what)
			}
		})
	}
}

func TestAClosedClient(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})

	var client *sshclient.Client

	left := track(t, func() { client = connect(t, s.spec(t)) })

	n, _ := left.left()
	require.Positive(t, n)

	ended := make(chan error, 1)

	go func() { ended <- client.Wait() }()

	require.NoError(t, client.Close())
	require.NoError(t, client.Close())
	require.NoError(t, <-ended)
	require.NoError(t, client.Wait())

	_, err := client.DialContext(t.Context(), "tcp", greeter(t))
	require.ErrorIs(t, err, sshclient.ErrClosed)
	require.NotErrorIs(t, err, sshclient.ErrConnectionLost)

	left.requireNone(t)
	requireNoConnection(t, s)
}

func TestAClientLostThroughAnotherWhoseServerHasGone(t *testing.T) {
	t.Parallel()

	outer, inner := startServer(t, serverOptions{}), startServer(t, serverOptions{})
	first := connect(t, outer.spec(t))

	spec := inner.spec(t)
	spec.KeepAliveInterval = keepAlive

	var second *sshclient.Client

	left := track(t, func() { second = connect(t, spec, sshclient.WithDialContext(first.DialContext)) })

	outer.answers.shut()

	require.ErrorIs(t, waitFor(t, second), sshclient.ErrConnectionLost)
	require.NoError(t, second.Close())

	// What's left waits for the outer server, and ends with the client that carries it.
	require.NoError(t, first.Close())
	left.requireNone(t)
}

func TestConnectionsOpenFromTheServersSide(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{hosts: map[string]string{"db.internal:5432": greeter(t)}})
	client := connect(t, s.spec(t))

	conn, err := client.DialContext(t.Context(), "tcp", "db.internal:5432")
	require.NoError(t, err)
	assert.Equal(t, "hello", read(t, conn))
}

func TestTheContextOnlyBoundsOpeningTheConnection(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{hosts: map[string]string{"db.internal:5432": greeter(t)}})
	client := connect(t, s.spec(t))

	ctx, cancel := context.WithCancel(t.Context())
	conn, err := client.DialContext(ctx, "tcp", "db.internal:5432")
	require.NoError(t, err)
	cancel()

	assert.Equal(t, "hello", read(t, conn))
}

func TestOpeningAConnectionEndsWithItsContext(t *testing.T) {
	t.Parallel()

	target, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	defer target.Close()

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))

	s.steps[stepForward].shut()

	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)

	var opened <-chan error

	left := track(t, func() { opened = dial(ctx, client, target.Addr().String()) })

	s.awaitStep(t, stepForward, 1)
	cancel(errShutdown)

	err = promptly(t, opened)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, errShutdown)
	require.ErrorContains(t, err, target.Addr().String())

	// The server opens it after all, and it's closed rather than left open for nobody.
	s.steps[stepForward].open()

	late, err := target.Accept()
	require.NoError(t, err)

	defer late.Close()

	assert.Empty(t, read(t, late))
	left.requireNone(t)
	requireUp(t, client)
}

func TestAConnectionTheServerRefuses(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{refuse: []string{stepForward}})
	client := connect(t, s.spec(t))

	_, err := client.DialContext(t.Context(), "tcp", "127.0.0.1:1")

	var refused *ssh.OpenChannelError

	require.ErrorAs(t, err, &refused)
	assert.Equal(t, ssh.Prohibited, refused.Reason)
	require.NotErrorIs(t, err, sshclient.ErrConnectionLost)
	require.ErrorContains(t, err, "127.0.0.1:1")

	// One that never reaches the server is the caller's own mistake.
	_, err = client.DialContext(t.Context(), "tcp", "no port")
	require.Error(t, err)
	require.NotErrorIs(t, err, sshclient.ErrConnectionLost)
}

func TestAnAddressThatCantBeSentFailsAlone(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	other := background(ctx, client, []string{"sleep", "600"})

	s.awaitStep(t, stepExec, 1)

	for name, tt := range map[string]struct{ network, addr string }{
		"a NUL byte":                     {network: "tcp", addr: "db\x00.internal:5432"},
		"a host name of 300 KiB":         {network: "tcp", addr: strings.Repeat("x", 300<<10) + ":5432"},
		"a NUL byte in a socket's path":  {network: "unix", addr: "/run/\x00.sock"},
		"a socket's path that's 300 KiB": {network: "unix", addr: "/" + strings.Repeat("x", 300<<10)},
	} {
		_, err := client.DialContext(t.Context(), tt.network, tt.addr)

		require.ErrorIs(t, err, sshclient.ErrInvalidAddress, name)
		assert.Less(t, len(err.Error()), 600, name)
	}

	assert.Zero(t, s.reached(stepForward), "nothing reached the server")

	// The longest that's sent, and an address that x/crypto refuses for itself.
	_, err := client.DialContext(t.Context(), "tcp", strings.Repeat("x", 255)+":5432")
	require.Error(t, err)
	require.NotErrorIs(t, err, sshclient.ErrInvalidAddress)
	assert.Equal(t, 1, s.reached(stepForward))

	_, err = client.DialContext(t.Context(), "tcp", "db.internal")

	var malformed *net.AddrError

	require.ErrorAs(t, err, &malformed)
	require.NotErrorIs(t, err, sshclient.ErrInvalidAddress)

	requireUp(t, client)

	select {
	case err = <-other:
		require.FailNow(t, "the other command ended", err)
	default:
	}
}

func TestAConnectionThatIsOpeningWhenTheServerDropsTheClient(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))

	s.steps[stepForward].shut()

	opened := dial(t.Context(), client, "127.0.0.1:1")

	s.awaitStep(t, stepForward, 1)
	s.drop()
	require.ErrorIs(t, inTheEnd(t, opened), sshclient.ErrConnectionLost)
}

func TestEverythingEndsWithAClientThatIsClosedMeanwhile(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))

	s.answers.shut()

	go func() {
		time.Sleep(50 * time.Millisecond) // long enough to be waiting for the server
		assert.NoError(t, client.Close())
	}()

	_, err := client.DialContext(t.Context(), "tcp", "127.0.0.1:1")
	require.ErrorIs(t, err, sshclient.ErrClosed)
}
