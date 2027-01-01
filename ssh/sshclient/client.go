package sshclient

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/melbahja/goph"
	"golang.org/x/crypto/ssh"
)

// closeTimeout bounds [Client.Close]: long enough for a slow server to answer the start of a command and then the signal
// to stop it, and short enough that a program closing its client on the way out isn't held up by one that never will.
const closeTimeout = 2 * time.Second

// maxName is the longest host name or socket path sent, in bytes. A host name has at most 253 characters, and an IP
// address and a socket's path fewer.
const maxName = 255

// Client is one connection to an SSH server, which a [Provider] returns connected. It never reconnects: once it ends,
// for any reason, it stays ended, and the caller connects again for another. The caller closes it. Every method is safe
// for concurrent use.
type Client struct {
	goph   *goph.Client
	logger *slog.Logger

	// life ends with the client, and its cause is the first reason to end it: [ErrClosed] or [ErrConnectionLost].
	life context.Context
	end  context.CancelCauseFunc

	// commands counts those running, or whose signal to stop the server hasn't handled yet. mu keeps one from being
	// counted once the caller has closed the client, when Close may be waiting for them.
	mu       sync.Mutex
	commands sync.WaitGroup
	closing  sync.Once

	// unsent is the probe waiting for the one before it to be answered, or nil. mu guards it, and probing is held by the
	// one that's been sent.
	unsent  *probe
	probing sync.Mutex
}

// probe is a request for a sign of life, which everyone who asked before it was sent shares.
type probe struct {
	// sent is closed as it's sent.
	sent chan struct{}

	// answered is closed once the server has answered, or can't: err is then why the connection couldn't carry it.
	answered chan struct{}
	err      error
}

// newClient returns a client for conn, which it closes when a keepalive goes unanswered for interval.
func newClient(conn *ssh.Client, logger *slog.Logger, interval time.Duration) *Client {
	life, end := context.WithCancelCause(context.Background())
	c := &Client{goph: &goph.Client{Client: conn}, logger: logger, life: life, end: end}

	go func() { c.lose(conn.Wait()) }()
	go c.keepAlive(interval)

	return c
}

// DialContext opens a connection to addr from the server's side, where its host name is resolved. network is "tcp",
// "tcp4" or "tcp6". ctx bounds opening the connection and not its use, and ending it returns at once with an error
// matching both its error and its cause, whether or not the client has ended too.
//
// A read on the connection returns [io.EOF] only when the other side ended the stream. When the client was lost or closed
// first, reads return what had arrived, then [ErrConnectionLost] or [ErrClosed], and writes fail with the same. Telling
// them apart costs one round trip, at the end of the stream. A write once the other side has closed the connection fails
// with [syscall.EPIPE], as a [net.TCPConn]'s does.
//
// The connection refuses every deadline, which database drivers and net/http rely on, and its addresses are zero.
// Closing it returns at once and ends a write that's blocked, whatever the link to the server is doing. A read already
// waiting ends when the server answers or the client's connection has closed, which after [Client.Close] can take as
// long as that does, and closing it doesn't hurry that. It has a CloseWrite method, as a [net.TCPConn] does.
func (c *Client) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	err := checkAddress(network, addr)
	if err != nil {
		return nil, fmt.Errorf("opening connection: %w", err)
	}

	conn, err := c.open(ctx, network, addr)
	if err != nil {
		return nil, fmt.Errorf("opening connection to %s: %w", addr, err)
	}

	return conn, nil
}

// checkAddress fails for an address that would end the connection for everyone using it, were it sent. One that x/crypto
// can't split is left to it, since it never sends that.
func checkAddress(network, addr string) error {
	name := addr // a socket's path

	if network != "unix" {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil //nolint:nilerr // See above.
		}

		name = host
	}

	if len(name) > maxName {
		return fmt.Errorf(
			"%w: %q... is %d bytes, and the longest is %d",
			ErrInvalidAddress,
			name[:64],
			len(name),
			maxName,
		)
	}

	if strings.ContainsRune(name, 0) {
		return fmt.Errorf("%w: %q has a NUL byte", ErrInvalidAddress, addr)
	}

	return nil
}

// Goph returns a goph client over the same connection, for SFTP: its NewSftp, Upload and Download. Those take no
// context. Its methods that run commands don't quote their arguments, and leave the program running when a context
// ends; [Client.Run] does neither. The connection stays the Client's to close.
func (c *Client) Goph() *goph.Client {
	return c.goph
}

// Wait waits until the client ends. It returns nil once the caller has closed it, and [ErrConnectionLost] with the cause
// when the connection was lost first, however often it's called.
func (c *Client) Wait() error {
	<-c.life.Done()

	if c.closedByCaller() {
		return nil
	}

	return context.Cause(c.life)
}

// Close ends the client at once, failing whatever is using it with [ErrClosed], then closes its connection. Before that
// it waits until the server has handled the signal to stop each command that was running, or that a context has just
// ended, so closing the client right after a cancel doesn't leave a program running. That's a round trip, and up to 2
// seconds when the server isn't answering, or when a connection that [WithDialContext] gave is slow to close. Close
// always returns nil, and does nothing to a client whose connection was lost.
func (c *Client) Close() error {
	c.mu.Lock()
	c.end(ErrClosed)
	c.mu.Unlock()

	// Whoever found the connection lost closes it.
	if !c.closedByCaller() {
		return nil
	}

	c.closing.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
		defer cancel()

		within(ctx, c.commands.Wait)
		within(ctx, func() { _ = c.goph.Close() })
	})

	return nil
}

// closedByCaller reports whether the client ended because its own caller closed it. One that was lost because the client
// carrying it was closed has [ErrClosed] too, inside its cause.
func (c *Client) closedByCaller() bool {
	return context.Cause(c.life) == ErrClosed //nolint:errorlint // See above.
}

// open opens a connection to addr, closing one that opens after ctx or the client has ended.
func (c *Client) open(ctx context.Context, network, addr string) (net.Conn, error) {
	if err := c.ended(ctx); err != nil {
		return nil, err
	}

	opening, stop := c.during(ctx)
	defer stop()

	conn, err := await(opening,
		func() (net.Conn, error) { return c.goph.Dial(network, addr) },
		func(late net.Conn) { _ = late.Close() },
	)

	if _, ok := refusal(err); ok {
		return nil, err
	}

	if err != nil {
		return nil, c.explain(ctx, err)
	}

	return newTunnel(conn, c), nil
}

// refusal returns err as a server's refusal to open a channel, which shows that the client is up. x/crypto returns it
// bare; one further inside err is about another connection, such as the one that carries this.
func refusal(err error) (*ssh.OpenChannelError, bool) {
	refused, ok := err.(*ssh.OpenChannelError) //nolint:errorlint // See above.

	return refused, ok
}

// during returns a context that ends with ctx or the client, whichever is first, and a function that ends it.
func (c *Client) during(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	forget := context.AfterFunc(c.life, cancel)

	return ctx, func() {
		forget()
		cancel()
	}
}

// enter counts a command that's about to run, or returns why nothing more can be done with the client under ctx.
func (c *Client) enter(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.ended(ctx); err != nil {
		return err
	}

	c.commands.Add(1)

	return nil
}

// ended returns why nothing more can be done with the client under ctx, or nil when it can. ctx comes first: a program on
// its way out cancels its work and then closes the client, and the cancel is why the work ended.
func (c *Client) ended(ctx context.Context) error {
	if ctx.Err() != nil {
		return contextError(ctx)
	}

	if c.life.Err() != nil {
		return context.Cause(c.life)
	}

	return nil
}

// explain returns why something ended with err, which can be nil: err itself, or what ended ctx or the client. A server
// slow to answer while ctx ends leaves the client alone, since others may be using it and the keepalive decides that.
func (c *Client) explain(ctx context.Context, err error) error {
	// Something that ended with ctx or the client has the server's answer too, when the client is only just closing.
	if c.ended(ctx) == nil && c.answers(ctx.Done()) {
		return err
	}

	return c.ended(ctx)
}

// answers reports whether the server answered a keepalive before the client ended or done was closed. When a connection
// drops, x/crypto ends whatever is using it before it says the connection is gone, so only an answer shows that what
// ended did so by itself. One the connection can't carry ends the client.
func (c *Client) answers(done <-chan struct{}) bool {
	p := c.probe()

	select {
	case <-p.answered:
		if p.err != nil {
			c.lose(p.err)
		}

		return p.err == nil
	case <-done:
	case <-c.life.Done():
	}

	return false
}

// lose ends the client as lost for cause, then closes its connection, which can block and so gets its own goroutine.
func (c *Client) lose(cause error) {
	// What was using the client returns this too, and a reader takes io.EOF for the end of what it was reading.
	if cause == io.EOF { //nolint:errorlint // x/crypto returns it bare.
		cause = io.ErrUnexpectedEOF
	}

	c.end(fmt.Errorf("%w: %w", ErrConnectionLost, cause))

	go func() { _ = c.goph.Close() }()
}

// probe asks the server for a sign of life, after everything the caller has sent. Any answer is one, a refusal being how
// servers answer a request they don't know. x/crypto sends one request at a time, so callers share the one that's next:
// one each could hold up the client's own keepalive for longer than it waits.
func (c *Client) probe() *probe {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.unsent == nil {
		c.unsent = &probe{sent: make(chan struct{}), answered: make(chan struct{})}

		go c.send(c.unsent)
	}

	return c.unsent
}

// send sends p once the probe before it has been answered.
func (c *Client) send(p *probe) {
	c.probing.Lock()
	defer c.probing.Unlock()

	c.mu.Lock()
	c.unsent = nil
	c.mu.Unlock()

	close(p.sent)

	_, _, p.err = c.goph.SendRequest("keepalive@openssh.com", true, nil)

	close(p.answered)
}

// keepAlive probes the server until the client ends, an interval after each answer, and ends it when an interval passes
// with none. Each wait has a timer of its own: a ticker that fires late, as after the process was paused, fires again on
// its old schedule, which can leave an answer hardly any time.
func (c *Client) keepAlive(interval time.Duration) {
	for {
		select {
		case <-time.After(interval):
		case <-c.life.Done():
			return
		}

		p := c.probe()

		// The probe is sent once the one before it is answered, a sign of life too, and has its own interval from then.
		for _, done := range []<-chan struct{}{p.sent, p.answered} {
			select {
			case <-done:
			case <-time.After(interval):
				c.logger.LogAttrs(c.life, slog.LevelWarn, "ssh connection lost",
					slog.Duration("keepalive_interval", interval))
				c.lose(fmt.Errorf("no answer to a keepalive within %s", interval))

				return
			case <-c.life.Done():
				return
			}
		}

		if p.err != nil {
			c.lose(p.err)

			return
		}
	}
}
