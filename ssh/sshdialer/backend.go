package sshdialer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/ssh/sshclient"
)

// Params is [New]'s input beside the dialer's own.
type Params struct {
	fx.In

	// Provider connects to the SSH server.
	Provider sshclient.Provider

	// Logger receives a record of each reconnect. Nil, or none in the graph, discards them.
	Logger *slog.Logger `optional:"true"`
}

// Backend is a dialer's way out through an SSH server: a [dialer.Backend] with one SSH connection, which all of the
// dialer's connections share. The first to need it makes it, and after a loss so does the next. Nothing reconnects in the
// background. Build one with [New]. It's safe for concurrent use.
type Backend struct {
	name    string
	spec    sshclient.Spec
	connect sshclient.Provider
	logger  *slog.Logger

	// closing ends as the backend closes, and with it an attempt to connect.
	closing context.Context
	end     context.CancelFunc

	// running counts the connections being made or in use, each followed by a goroutine until it has ended.
	running sync.WaitGroup

	// mu guards current and lost, and is never held while something connects, dials or closes.
	mu sync.Mutex

	// current is the SSH connection in use, or the attempt to make it, or nil.
	current *connection

	// lost is why the last connection ended, or nil when none has.
	lost error
}

// connection is an SSH connection, from the attempt to make it on.
type connection struct {
	// made is closed once the attempt is over, with client or err set by then.
	made   chan struct{}
	client *sshclient.Client
	err    error

	// lost is why the connection before it ended, or nil when there was none.
	lost error
}

// New returns the backend of the dialer name, through the server cfg names, for [dialer.New]; [Module] builds its own. It
// connects nothing. It fails with every problem with cfg, each under its key, as sshclient reports them, and with s's.
func New(name string, cfg sshclient.Config, s Settings, p Params) (*Backend, error) {
	if err := configvalidator.Validate(&cfg); err != nil {
		return nil, err //nolint:wrapcheck // dialer puts them under the operator's key, and only as they are
	}

	if err := s.check(); err != nil {
		return nil, err
	}

	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	closing, end := context.WithCancel(context.Background())

	return &Backend{
		name:    name,
		spec:    sshclient.Spec{Config: cfg, Settings: s.Settings},
		connect: p.Provider,
		logger:  logger,
		closing: closing,
		end:     end,
	}, nil
}

// Open connects to the SSH server, unless a dial has already, which proves that the server is there, is the one the known
// hosts file lists and lets the user in. It doesn't prove that the server forwards connections, which it says only when
// it's asked for one.
func (b *Backend) Open(ctx context.Context) error {
	_, err := b.await(ctx, b.join())

	return err
}

// DialContext opens a connection to addr from the SSH server's side, where its host name is resolved, connecting to the
// server first when nothing has or the connection was lost. Dials that need it meanwhile wait for the same attempt, each
// until its own ctx ends, and get its error when it fails; the next dial then tries again. A dial that finds the
// connection lost tries once more on a new one.
//
// What it returns keeps [net.Conn]'s contract, and has no socket of its own. Once the SSH connection is lost, its reads
// and writes fail with a [*net.OpError] that matches [sshclient.ErrConnectionLost], and with [sshclient.ErrClosed] once
// the backend has closed.
func (b *Backend) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	c := b.join()
	tunnel, err := b.dial(ctx, c, network, addr)

	// It can be lost for a moment before anything here knows. A second loss means the server is the problem.
	if errors.Is(err, sshclient.ErrConnectionLost) {
		b.forget(c)

		tunnel, err = b.dial(ctx, b.join(), network, addr)
	}

	if err != nil {
		return nil, err
	}

	return newConn(tunnel, network, addr), nil
}

// Close ends an attempt to connect, and the SSH connection with everything that goes through it. What was written just
// before it can be lost, unless the other side has answered it. It returns by the time ctx ends.
func (b *Backend) Close(ctx context.Context) error {
	b.mu.Lock()
	b.end()

	var client *sshclient.Client

	if b.current != nil {
		client = b.current.client
	}

	b.mu.Unlock()

	closed := make(chan struct{})

	go func() {
		defer close(closed)

		if client != nil {
			_ = client.Close() // always nil
		}

		b.running.Wait()
	}()

	select {
	case <-closed:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("closing the ssh connection: %w", contextError(ctx))
	}
}

// dial opens a connection to addr through c, once it's made.
func (b *Backend) dial(ctx context.Context, c *connection, network, addr string) (net.Conn, error) {
	client, err := b.await(ctx, c)
	if err != nil {
		return nil, err
	}

	tunnel, err := client.DialContext(ctx, network, addr)

	if err != nil && ctx.Err() == nil && b.closing.Err() != nil {
		return nil, dialer.ErrClosed
	}

	return tunnel, err //nolint:wrapcheck // sshclient's error names the address
}

// await waits for the attempt to make c, until ctx ends.
func (b *Backend) await(ctx context.Context, c *connection) (*sshclient.Client, error) {
	select {
	case <-c.made:
		return c.client, c.err
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for the ssh connection: %w", contextError(ctx))
	}
}

// join returns the current connection, made or not, starting an attempt when there's none.
func (b *Backend) join() *connection {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.current != nil {
		return b.current
	}

	c := &connection{made: make(chan struct{})}

	if b.closing.Err() != nil {
		c.err = dialer.ErrClosed
		close(c.made)

		return c
	}

	b.current = c
	b.running.Go(func() { b.run(c) })

	return c
}

// run makes c and follows it until it ends. The attempt is nobody's in particular, so only closing the backend ends it.
func (b *Backend) run(c *connection) {
	client, err := b.connect(b.closing, b.spec, sshclient.WithName(b.name))

	inUse := b.settle(c, client, err)

	if inUse && c.lost != nil {
		b.logger.LogAttrs(b.closing, slog.LevelInfo, "ssh connection made again",
			slog.String("dialer", b.name), slog.Any("error", c.lost))
	}

	close(c.made)

	if !inUse {
		if client != nil {
			_ = client.Close()
		}

		return
	}

	_ = client.Wait()

	b.forget(c)
}

// settle records what became of the attempt to make c, and reports whether c is in use.
func (b *Backend) settle(c *connection, client *sshclient.Client, err error) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closing.Err() != nil {
		err = dialer.ErrClosed
	}

	if err != nil {
		c.err = err
		b.current = nil

		return false
	}

	c.client, c.lost = client, b.lost

	return true
}

// forget makes the next dial connect anew, now that c has ended. It does nothing once another has taken its place.
func (b *Backend) forget(c *connection) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.current != c {
		return
	}

	// It returns at once, since the client has ended.
	b.current, b.lost = nil, c.client.Wait()
}

// contextError returns an error for a context that has ended, matching both its error and its cause.
func contextError(ctx context.Context) error {
	err, cause := ctx.Err(), context.Cause(ctx)

	if errors.Is(cause, err) {
		return cause
	}

	return fmt.Errorf("%w: %w", err, cause)
}
