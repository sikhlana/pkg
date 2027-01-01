package sshclient

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"time"

	"go.uber.org/fx"
	"golang.org/x/crypto/ssh"

	"go.saifmahmud.name/pkg/config/configvalidator"
)

// Provider connects to an SSH server and returns the [Client], connected. It validates the Spec's Config, then checks
// its Settings, each problem under its field path, such as Settings.ConnectTimeout. It reads the key, its passphrase and
// the known hosts file anew for each call, before it dials anything, so a missing one fails at once and a rotated one is
// used.
//
// It then tries the addresses in turn, each attempt bounded as a whole by Settings.ConnectTimeout, and logs those it
// skipped once one connects. The error when none does names every address with its own cause. An agent that can't be
// reached, or doesn't list its keys in time, fails the call without trying another address, even when there's a key too.
// ctx ends connecting at once, whatever the files, the server or the agent are doing, with an error matching both ctx's
// error and its cause; it has no say over the connected client. Reading the files has no other bound. No error holds the
// key or its passphrase.
//
// The caller closes the client. opts set per-call options, such as [WithName], and a nil Option is skipped.
type Provider func(ctx context.Context, spec Spec, opts ...Option) (*Client, error)

// ProviderParams is [NewProvider]'s input.
type ProviderParams struct {
	fx.In

	// Logger receives the clients' records: an address that was skipped, a host key that wasn't checked and a connection
	// whose keepalive went unanswered. Nil, or none in the graph, discards them.
	Logger *slog.Logger `optional:"true"`
}

// NewProvider returns a Provider whose clients log through p.Logger.
func NewProvider(p ProviderParams) Provider {
	base := p.Logger

	if base == nil {
		base = slog.New(slog.DiscardHandler)
	}

	return func(ctx context.Context, spec Spec, opts ...Option) (*Client, error) {
		o := buildOptions(opts)
		logger := base

		if o.name != "" {
			logger = logger.With(slog.String("client", o.name))
		}

		if err := configvalidator.Validate(&spec.Config); err != nil {
			return nil, fmt.Errorf("validating config: %w", err)
		}

		if err := configvalidator.ValidateField(&spec, &spec.Settings); err != nil {
			return nil, fmt.Errorf("validating settings: %w", err)
		}

		c, err := newConnector(ctx, spec, o, logger)
		if err != nil {
			return nil, err
		}

		return c.connect(ctx)
	}
}

// Option sets a per-call option of a [Provider].
type Option func(*options)

// options holds what a Provider's Options set for one call.
type options struct {
	name string
	dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// buildOptions applies opts in order, skipping a nil Option.
func buildOptions(opts []Option) options {
	o := options{dial: (&net.Dialer{}).DialContext}

	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}

	return o
}

// WithName names the client: every record about it carries the name as the client attribute. An empty name adds
// nothing.
func WithName(name string) Option {
	return func(o *options) {
		o.name = name
	}
}

// WithDialContext makes dial open the connection to the server, in place of a [net.Dialer]: another client's
// [Client.DialContext] reaches a host behind that client's server. dial gets the address as the config gives it, and a
// context that ends with the attempt; one that ignores it holds nothing up, and the connection it returns late is
// closed. The host key is still checked against the configured address. A nil dial leaves the net.Dialer.
func WithDialContext(dial func(ctx context.Context, network, addr string) (net.Conn, error)) Option {
	return func(o *options) {
		if dial != nil {
			o.dial = dial
		}
	}
}

// connector connects one client. It holds what its config's files said when the Provider was called.
type connector struct {
	spec   Spec
	dial   func(ctx context.Context, network, addr string) (net.Conn, error)
	logger *slog.Logger

	// signers holds the config's key, and nothing without one.
	signers []ssh.Signer

	// hostKeys is nil when host key checks are off.
	hostKeys *hostKeys
}

// newConnector reads the files spec's Config names.
func newConnector(ctx context.Context, spec Spec, o options, logger *slog.Logger) (*connector, error) {
	c := &connector{spec: spec, dial: o.dial, logger: logger}

	if spec.Config.Key.IsSet() {
		key, err := readKey(ctx, spec.Config)
		if err != nil {
			return nil, err
		}

		c.signers = []ssh.Signer{key}
	}

	if !spec.Config.InsecureIgnoreHostKey {
		var err error

		c.hostKeys, err = readHostKeys(ctx, spec.Config.KnownHostsFile)
		if err != nil {
			return nil, err
		}
	}

	return c, nil
}

// connect tries the addresses in turn until one connects.
func (c *connector) connect(ctx context.Context) (*Client, error) {
	type skip struct {
		addr string
		err  error
	}

	var (
		skipped  []skip
		failures []error
	)

	for _, addr := range c.spec.Config.Addrs {
		conn, last, err := c.attempt(ctx, addr)
		if err == nil {
			for _, s := range skipped {
				c.logger.LogAttrs(ctx, slog.LevelWarn, "ssh address skipped",
					slog.String("addr", s.addr), slog.Any("error", s.err))
			}

			if c.hostKeys == nil {
				c.logger.LogAttrs(ctx, slog.LevelWarn, "ssh host key not checked", slog.String("addr", addr))
			}

			return newClient(conn, c.logger.With(slog.String("addr", addr)), c.spec.keepAliveInterval()), nil
		}

		if last {
			failures = append(failures, err)

			break
		}

		skipped = append(skipped, skip{addr: addr, err: err})
		failures = append(failures, fmt.Errorf("%s: %w", addr, err))

		if ctx.Err() != nil {
			break
		}
	}

	return nil, fmt.Errorf("connecting: %w", errors.Join(failures...))
}

// attempt connects to addr within the connect timeout, returning as soon as that or ctx ends. It also reports whether it
// failed for a reason that's the same for every address, which is its own agent: the function that opens the connection
// may use another, for a bastion that the next address doesn't need.
func (c *connector) attempt(ctx context.Context, addr string) (*ssh.Client, bool, error) {
	timeout := c.spec.connectTimeout()

	ctx, cancel := context.WithTimeoutCause(ctx, timeout, fmt.Errorf("no connection within %s", timeout))
	defer cancel()

	offer := &keyOffer{signers: slices.Clone(c.signers)}

	if path := c.spec.Config.AgentSocketPath; path != "" {
		keys, err := openAgent(ctx, path)
		if err != nil {
			return nil, true, err
		}
		defer keys.close()

		offer.addAgents(keys.signers)
	}

	config := &ssh.ClientConfig{User: c.spec.Config.User, AuthCallback: offer.next}
	explain := func(err error) error { return err }

	if c.hostKeys == nil {
		config.HostKeyCallback = ssh.InsecureIgnoreHostKey() //nolint:gosec // The operator turned checks off.
	} else {
		check, err := c.hostKeys.checkFor(addr)
		if err != nil {
			return nil, false, orEnded(ctx, err)
		}

		config.HostKeyCallback, config.HostKeyAlgorithms, explain = check.check, check.algorithms, check.explain
	}

	conn, err := await(ctx,
		func() (*ssh.Client, error) { return c.handshake(ctx, addr, config, explain) },
		func(late *ssh.Client) { _ = late.Close() },
	)

	return conn, false, err
}

// handshake opens a connection to addr and authenticates over it, closing it as soon as ctx ends. It may return long
// after that: closing a connection through another server doesn't end a read on it until that server answers, and such a
// connection refuses deadlines. explain is given the error of the handshake alone, since one from opening the connection
// can be another handshake's.
func (c *connector) handshake(
	ctx context.Context,
	addr string,
	config *ssh.ClientConfig,
	explain func(err error) error,
) (*ssh.Client, error) {
	conn, err := c.dial(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}

	// AfterFunc runs it in a goroutine of its own, since closing can block too.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })

	sshConn, channels, requests, err := ssh.NewClientConn(conn, addr, config)
	inTime := stop()

	if err != nil {
		return nil, explain(err)
	}

	client := ssh.NewClient(sshConn, channels, requests)

	// ctx ended as the handshake did, so the connection is closing.
	if !inTime {
		_ = client.Close()

		return nil, contextError(ctx)
	}

	return client, nil
}

// await returns what work returns, or the context's error as soon as it ends. work then runs on by itself, and discard
// gets what it returns if it succeeds; a nil discard drops it.
func await[T any](ctx context.Context, work func() (T, error), discard func(late T)) (T, error) {
	type result struct {
		value T
		err   error
	}

	done := make(chan result)

	go func() {
		value, err := work()

		select {
		case done <- result{value, err}:
		case <-ctx.Done():
			if err == nil && discard != nil {
				discard(value)
			}
		}
	}()

	select {
	case r := <-done:
		return r.value, orEnded(ctx, r.err)
	case <-ctx.Done():
		var zero T

		return zero, contextError(ctx)
	}
}

// within runs work, and returns when it's done or as soon as ctx ends. work then runs on by itself.
func within(ctx context.Context, work func()) {
	_, _ = await(ctx, func() (struct{}, error) {
		work()

		return struct{}{}, nil
	}, nil)
}

// orEnded returns err, or the context's error when it has ended, since that's what err then comes from.
func orEnded(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}

	// A dialer gives up at the context's deadline by a timer of its own, which can go off just before the context's.
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		<-ctx.Done()
	}

	if ctx.Err() != nil {
		return contextError(ctx)
	}

	return err
}

// contextError returns an error for a context that has ended, matching both its error and its cause.
func contextError(ctx context.Context) error {
	err, cause := ctx.Err(), context.Cause(ctx)

	if errors.Is(cause, err) {
		return cause
	}

	return fmt.Errorf("%w: %w", err, cause)
}
