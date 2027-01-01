package sshclient_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/ssh/sshclient"
)

// errShutdown is the cause a test cancels a context with.
var errShutdown = errors.New("shutting down")

// warnings returns the warnings in l that have message.
func (l *logs) warnings(t *testing.T, message string) []map[string]any {
	t.Helper()

	var found []map[string]any

	for _, record := range l.records(t) {
		if record["level"] == "WARN" && record["msg"] == message {
			found = append(found, record)
		}
	}

	return found
}

// requireNoConnection waits until every connection to s has ended.
func requireNoConnection(t *testing.T, s *server) {
	t.Helper()

	require.Eventually(t, func() bool {
		_, open := s.connections()

		return open == 0
	}, eventually, poll, "a connection was left behind")
}

func TestTheProviderValidatesTheConfigThenTheSettings(t *testing.T) {
	t.Parallel()

	err := refuse(t, sshclient.Spec{ConnectTimeout: -time.Second})
	assert.Len(t, problems(t, err), 4)
	require.ErrorContains(t, err, "validating config")

	err = refuse(t, sshclient.Spec{
		Config:         minimal(),
		ConnectTimeout: -time.Second, KeepAliveInterval: -time.Second,
	})
	found := problems(t, err)
	assert.Len(t, found, 2)
	assert.Contains(t, found, "Settings.ConnectTimeout")
	assert.Contains(t, found, "Settings.KeepAliveInterval")

	_, ok := errors.AsType[*configvalidator.RuleError](found["Settings.ConnectTimeout"])
	assert.True(t, ok)
}

func TestRotatedFilesAreReadByTheNextConnection(t *testing.T) {
	t.Parallel()

	old := startServer(t, serverOptions{})
	rotated := startServer(t, serverOptions{})

	keyFile := writeFile(t, "key", string(encode(t, old.user, "")))
	spec := old.spec(t)
	spec.Config.Key = fileValue[[]byte](t, keyFile)
	connect(t, spec)

	require.NoError(t, os.WriteFile(keyFile, encode(t, rotated.user, ""), 0o600))
	require.NoError(t, os.WriteFile(
		spec.Config.KnownHostsFile,
		[]byte(hostLine(rotated.addr, rotated.options.hostKeys[0])+"\n"),
		0o600,
	))

	spec.Config.Addrs = []string{rotated.addr}
	connect(t, spec)
}

func TestAMissingKeyFile(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	spec := s.spec(t)
	spec.Config.Key = fileValue[[]byte](t, "/nonexistent/key")

	err := refuse(t, spec)

	require.ErrorIs(t, err, fs.ErrNotExist)
	require.ErrorContains(t, err, "/nonexistent/key")
}

func TestAddressesAreTriedInTurnWhateverFails(t *testing.T) {
	t.Parallel()

	stranger := startServer(t, serverOptions{users: []ssh.PublicKey{newKey(t, ssh.KeyAlgoED25519).PublicKey()}})
	silent := startServer(t, serverOptions{silent: true})
	unlisted := startServer(t, serverOptions{})

	for name, first := range map[string]string{
		"nothing answers":               refusingAddr(t),
		"it says nothing":               silent.addr,
		"its host key is unknown":       unlisted.addr,
		"it doesn't accept the user":    stranger.addr,
		"its host key isn't the listed": startServer(t, serverOptions{}).addr,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var records logs

			s := startServer(t, serverOptions{})
			spec := s.spec(t)
			spec.Config.Addrs = []string{first, s.addr, refusingAddr(t)}

			// The healthy address after it gets no longer than this either, so it's enough for a busy machine.
			if first == silent.addr {
				spec.ConnectTimeout = 8 * time.Second
			}

			lines := []string{hostLine(s.addr, s.options.hostKeys[0])}

			switch first {
			case unlisted.addr:
			case stranger.addr:
				lines = append(lines, hostLine(first, stranger.options.hostKeys[0]))
			default:
				lines = append(lines, hostLine(first, s.options.hostKeys[0]))
			}

			spec.Config.KnownHostsFile = knownHosts(t, lines...)

			provider := sshclient.NewProvider(sshclient.ProviderParams{Logger: records.logger()})

			client, err := provider(t.Context(), spec, sshclient.WithName("bastion"), nil)
			require.NoError(t, err)

			defer client.Close()

			skipped := records.warnings(t, "ssh address skipped")
			require.Len(t, skipped, 1)
			assert.Equal(t, first, skipped[0]["addr"])
			assert.NotEmpty(t, skipped[0]["error"])
			assert.Equal(t, "bastion", skipped[0]["client"])
			assert.Len(t, records.records(t), 1, "and nothing else")
		})
	}
}

func TestEveryAddressDownNamesEachWithItsOwnCause(t *testing.T) {
	t.Parallel()

	down := refusingAddr(t)
	s := startServer(t, serverOptions{})
	spec := s.specKnowing(t, hostLine(down, s.options.hostKeys[0]))
	spec.Config.Addrs = []string{down, s.addr}

	err := refuse(t, spec)

	require.ErrorContains(t, err, down+": ")
	require.ErrorContains(t, err, s.addr+": unknown host key")
	require.ErrorIs(t, err, sshclient.ErrHostKeyUnknown)
}

func TestTheConnectTimeoutBoundsTheWholeAttempt(t *testing.T) {
	t.Parallel()

	stallSigning := func(_ int, op string) bool { return op == "sign" }

	for name, prepare := range map[string]func(t *testing.T) (*server, sshclient.Spec){
		"a server that says nothing": func(t *testing.T) (*server, sshclient.Spec) {
			t.Helper()

			s := startServer(t, serverOptions{silent: true})

			return s, s.spec(t)
		},
		"an agent that never signs": func(t *testing.T) (*server, sshclient.Spec) {
			t.Helper()

			s := startServer(t, serverOptions{})
			spec := s.spec(t)
			spec.Config.Key = configvalue.Bytes{}
			spec.Config.AgentSocketPath = startAgent(t, agentOptions{stall: stallSigning}, s.user)

			return s, spec
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s, spec := prepare(t)
			spec.ConnectTimeout = time.Second // enough for a busy machine to get as far as the stall

			var err error

			began := time.Now()
			left := track(t, func() { err = refuse(t, spec) })

			assert.Less(t, time.Since(began), prompt)
			assert.GreaterOrEqual(t, time.Since(began), spec.ConnectTimeout)
			require.ErrorIs(t, err, context.DeadlineExceeded)
			require.ErrorContains(t, err, s.addr)
			require.ErrorContains(t, err, spec.ConnectTimeout.String())
			left.requireNone(t)
			requireNoConnection(t, s)
		})
	}
}

func TestTheCallersContextEndsConnectingAtOnce(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{silent: true})
	spec := s.spec(t)
	spec.Config.Addrs = []string{s.addr, refusingAddr(t)}

	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)

	go func() {
		assert.Eventually(t, func() bool {
			accepted, _ := s.connections()

			return accepted == 1
		}, eventually, poll)

		cancel(errShutdown)
	}()

	var err error

	left := track(t, func() { _, err = sshclient.NewProvider(sshclient.ProviderParams{})(ctx, spec) })

	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, errShutdown)
	assert.NotContains(t, err.Error(), spec.Config.Addrs[1], "the next address isn't tried")
	left.requireNone(t)
	requireNoConnection(t, s)
}

func TestAContextThatEndedAlreadyDialsNothing(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})

	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errShutdown)

	_, err := sshclient.NewProvider(sshclient.ProviderParams{})(ctx, s.spec(t))

	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, errShutdown)

	attempts, _ := s.authentication()
	assert.Empty(t, attempts)
}

func TestASupplyFunctionThatStalls(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	spec := s.spec(t)
	spec.ConnectTimeout = 100 * time.Millisecond

	asked := make(chan string, 1)
	err := refuse(t, spec, sshclient.WithDialContext(
		func(ctx context.Context, network, addr string) (net.Conn, error) {
			asked <- network + " " + addr

			<-ctx.Done()

			return nil, ctx.Err()
		},
	))

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Equal(t, "tcp "+s.addr, <-asked)
}

func TestADialerThatGivesUpJustBeforeTheContextEnds(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	spec := s.spec(t)
	spec.ConnectTimeout = 2 * time.Millisecond

	// net.Dialer has a timer of its own for the context's deadline, which can fire first.
	hasty := sshclient.WithDialContext(func(ctx context.Context, _, _ string) (net.Conn, error) {
		deadline, _ := ctx.Deadline()

		for time.Now().Before(deadline) {
		}

		return nil, os.ErrDeadlineExceeded
	})

	for range 200 {
		require.ErrorIs(t, refuse(t, spec, hasty), context.DeadlineExceeded)
	}
}

func TestASupplyFunctionsOwnSSHFailureIsntThisConnections(t *testing.T) {
	t.Parallel()

	t.Run("a bastion's agent that can't be reached", func(t *testing.T) {
		t.Parallel()

		s := startServer(t, serverOptions{})
		behind := refusingAddr(t)

		bastion := s.spec(t)
		bastion.Config.AgentSocketPath = "/nonexistent/agent.sock"

		spec := s.specKnowing(t, hostLine(behind, s.options.hostKeys[0]), hostLine(s.addr, s.options.hostKeys[0]))
		spec.Config.Addrs = []string{behind, s.addr}

		// The next address doesn't need the bastion, so it's tried.
		connect(t, spec, sshclient.WithDialContext(
			func(ctx context.Context, network, addr string) (net.Conn, error) {
				if addr == behind {
					_, err := sshclient.NewProvider(sshclient.ProviderParams{})(ctx, bastion)

					return nil, err
				}

				var d net.Dialer

				return d.DialContext(ctx, network, addr)
			},
		))
	})

	t.Run("a bastion with no algorithm in common", func(t *testing.T) {
		t.Parallel()

		s := startServer(t, serverOptions{})
		mismatch := &ssh.AlgorithmNegotiationError{What: "host key", RequestedAlgorithms: []string{"the bastion's"}}

		err := refuse(t, s.spec(t), sshclient.WithDialContext(
			func(context.Context, string, string) (net.Conn, error) { return nil, mismatch },
		))

		require.ErrorIs(t, err, mismatch)
		require.NotErrorIs(t, err, sshclient.ErrNoHostKeyAlgorithm)
	})

	t.Run("a bastion lost to one during the handshake", func(t *testing.T) {
		t.Parallel()

		s := startServer(t, serverOptions{})
		mismatch := &ssh.AlgorithmNegotiationError{What: "host key", RequestedAlgorithms: []string{"the bastion's"}}

		err := refuse(t, s.spec(t), sshclient.WithDialContext(
			func(ctx context.Context, network, addr string) (net.Conn, error) {
				var d net.Dialer

				conn, err := d.DialContext(ctx, network, addr)

				return &brokenConn{
					Conn:   conn,
					err:    fmt.Errorf("bastion lost: %w", mismatch),
					broken: new(atomic.Bool),
				}, err
			},
		))

		require.ErrorIs(t, err, mismatch)
		require.NotErrorIs(t, err, sshclient.ErrNoHostKeyAlgorithm)
	})
}

// brokenConn is a connection that fails with err: at once when it's read, and once broken is set when it's written to.
type brokenConn struct {
	net.Conn

	err    error
	broken *atomic.Bool
	reads  bool
}

// Read fails, unless the connection only breaks for writes.
func (c *brokenConn) Read(p []byte) (int, error) {
	if !c.reads {
		return 0, c.err
	}

	return c.Conn.Read(p)
}

// Write fails once the connection is broken.
func (c *brokenConn) Write(p []byte) (int, error) {
	if c.broken.Load() {
		return 0, c.err
	}

	return c.Conn.Write(p)
}

func TestASupplyFunctionThatIgnoresItsContext(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	spec := s.spec(t)
	spec.ConnectTimeout = 100 * time.Millisecond

	release := make(chan struct{})

	left := track(t, func() {
		err := refuse(t, spec, sshclient.WithDialContext(
			func(_ context.Context, network, addr string) (net.Conn, error) {
				<-release

				return net.Dial(network, addr)
			},
		))
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})

	close(release)
	left.requireNone(t)
	requireNoConnection(t, s)
}

func TestANilSupplyFunctionLeavesTheDefault(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})

	requireRuns(t, connect(t, s.spec(t), sshclient.WithDialContext(nil)))
}

func TestThroughAnotherServer(t *testing.T) {
	t.Parallel()

	inner := startServer(t, serverOptions{})
	outer := startServer(t, serverOptions{hosts: map[string]string{"db-host.internal:22": inner.addr}})

	first := connect(t, outer.spec(t))

	spec := inner.specKnowing(t, hostLine("db-host.internal:22", inner.options.hostKeys[0]))
	spec.Config.Addrs = []string{"db-host.internal:22"}
	second := connect(t, spec, sshclient.WithDialContext(first.DialContext))

	requireRuns(t, second)
	assert.Equal(t, 1, inner.reached(stepExec), "on the inner host")
	assert.Zero(t, outer.reached(stepExec))

	spec.Config.KnownHostsFile = knownHosts(t, hostLine("db-host.internal:22", newKey(t, ssh.KeyAlgoED25519)))
	require.ErrorIs(t, refuse(t, spec, sshclient.WithDialContext(first.DialContext)), sshclient.ErrHostKeyChanged)
}

func TestThroughAServerThatStoppedAnswering(t *testing.T) {
	t.Parallel()

	for _, ends := range []string{"timeout", "context"} {
		t.Run("while the connection opens, ended by the "+ends, func(t *testing.T) {
			t.Parallel()

			outer := startServer(t, serverOptions{})
			first := connect(t, outer.spec(t))
			outer.answers.shut()

			inner := startServer(t, serverOptions{silent: true})

			requireBounded(t, first, outer, inner, ends, func() {})
		})

		t.Run("during the handshake, ended by the "+ends, func(t *testing.T) {
			t.Parallel()

			outer := startServer(t, serverOptions{})
			first := connect(t, outer.spec(t))

			// The inner server is silent, so its handshake is still waiting when the outer one goes quiet.
			inner := startServer(t, serverOptions{silent: true})

			requireBounded(t, first, outer, inner, ends, func() {
				require.Eventually(t, func() bool {
					accepted, _ := inner.connections()

					return accepted == 1
				}, eventually, poll)
				outer.answers.shut()
			})
		})
	}
}

// requireBounded connects to inner through first, whose server is outer, runs silence once that's under way, and
// requires that the timeout or the context ends it although outer answers nothing.
func requireBounded(t *testing.T, first *sshclient.Client, outer, inner *server, ends string, silence func()) {
	t.Helper()

	spec := inner.spec(t)

	if ends == "timeout" {
		spec.ConnectTimeout = time.Second
	}

	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)

	connected := make(chan error, 1)

	left := track(t, func() {
		go func() {
			_, err := sshclient.NewProvider(sshclient.ProviderParams{})(
				ctx, spec, sshclient.WithDialContext(first.DialContext),
			)

			connected <- err
		}()
	})

	silence()

	if ends == "context" {
		time.Sleep(50 * time.Millisecond) // long enough to be waiting for the server that's gone quiet
		cancel(errShutdown)
	}

	err := promptly(t, connected)

	if ends == "context" {
		require.ErrorIs(t, err, context.Canceled)
		require.ErrorIs(t, err, errShutdown)
	} else {
		require.ErrorIs(t, err, context.DeadlineExceeded)
	}

	// What was waiting for the outer server ends when it answers, and not before.
	outer.answers.open()
	left.requireNone(t)
	requireNoConnection(t, inner)
}

func TestAnAgentThatStallsForOneAddressAnswersTheNext(t *testing.T) {
	t.Parallel()

	var records logs

	first := startServer(t, serverOptions{})
	second := startServer(t, serverOptions{users: []ssh.PublicKey{signer(t, first.user).PublicKey()}})

	spec := first.specKnowing(t,
		hostLine(first.addr, first.options.hostKeys[0]),
		hostLine(second.addr, second.options.hostKeys[0]),
	)
	spec.Config.Addrs = []string{first.addr, second.addr}
	spec.Config.Key = configvalue.Bytes{}
	spec.Config.AgentSocketPath = startAgent(t, agentOptions{stall: func(conn int, op string) bool {
		return conn == 1 && op == "sign"
	}}, first.user)
	spec.ConnectTimeout = 8 * time.Second // the healthy address gets no longer, so it's enough for a busy machine

	client, err := sshclient.NewProvider(sshclient.ProviderParams{Logger: records.logger()})(t.Context(), spec)
	require.NoError(t, err)

	defer client.Close()

	skipped := records.warnings(t, "ssh address skipped")
	require.Len(t, skipped, 1)
	assert.Equal(t, first.addr, skipped[0]["addr"])
	requireNoConnection(t, first)
}

func TestAnAgentThatStopsAnsweringKeepsTheEarlierFailure(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	spec := s.spec(t)
	spec.Config.Addrs = []string{s.addr, refusingAddr(t), refusingAddr(t)}
	spec.Config.Key = configvalue.Bytes{}

	// OpenSSH's agent answers nobody while it waits for a person to confirm a signature.
	spec.Config.AgentSocketPath = startAgent(t, agentOptions{stall: func(conn int, op string) bool {
		return conn > 1 || op == "sign"
	}}, s.user)
	spec.ConnectTimeout = 2 * time.Second // enough for a busy machine to get as far as signing

	var err error

	left := track(t, func() { err = refuse(t, spec) })

	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.ErrorContains(t, err, s.addr+": ")
	require.ErrorContains(t, err, "keys of agent "+spec.Config.AgentSocketPath)
	assert.NotContains(t, err.Error(), spec.Config.Addrs[2])
	left.requireNone(t)
	requireNoConnection(t, s)
}

func TestChecksTurnedOffAreLoggedForEachConnection(t *testing.T) {
	t.Parallel()

	var records logs

	s := startServer(t, serverOptions{})
	spec := s.spec(t)
	spec.Config.KnownHostsFile = ""
	spec.Config.InsecureIgnoreHostKey = true

	provider := sshclient.NewProvider(sshclient.ProviderParams{Logger: records.logger()})

	for range 2 {
		client, err := provider(t.Context(), spec, sshclient.WithName("bastion"))
		require.NoError(t, err)
		require.NoError(t, client.Close())
	}

	unchecked := records.warnings(t, "ssh host key not checked")
	require.Len(t, unchecked, 2)
	assert.Equal(t, s.addr, unchecked[0]["addr"])
	assert.Equal(t, "bastion", unchecked[0]["client"])
}

func TestAConnectionThatWorksLogsNothing(t *testing.T) {
	t.Parallel()

	var records logs

	s := startServer(t, serverOptions{})
	client, err := sshclient.NewProvider(sshclient.ProviderParams{Logger: records.logger()})(t.Context(), s.spec(t))
	require.NoError(t, err)
	require.NoError(t, client.Close())
	assert.Empty(t, strings.TrimSpace(records.String()))
}

func TestARefusedUserLeavesNothingBehind(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{users: []ssh.PublicKey{newKey(t, ssh.KeyAlgoED25519).PublicKey()}})

	track(t, func() { refuse(t, s.spec(t)) }).requireNone(t)
	requireNoConnection(t, s)
}

// blockedConn is a connection whose Close never returns until the test lets it, as one through a server that isn't
// moving can.
type blockedConn struct {
	net.Conn

	closing *gate
}

// Close closes the connection once the gate is open.
func (c *blockedConn) Close() error {
	c.closing.pass()

	return c.Conn.Close()
}

func TestTheContextEndsConnectingWhileItsFilesAreRead(t *testing.T) {
	t.Parallel()

	for name, block := range map[string]func(t *testing.T, spec *sshclient.Spec){
		"a key that blocks": func(t *testing.T, spec *sshclient.Spec) {
			t.Helper()

			spec.Config.Key = fileValue[[]byte](t, blockingFile(t))
		},
		"a passphrase that blocks": func(t *testing.T, spec *sshclient.Spec) {
			t.Helper()

			spec.Config.Passphrase = fileValue[string](t, blockingFile(t))
		},
		"a known hosts file that blocks": func(t *testing.T, spec *sshclient.Spec) {
			t.Helper()

			spec.Config.KnownHostsFile = blockingFile(t)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := startServer(t, serverOptions{})
			spec := s.spec(t)
			block(t, &spec)

			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)

			connected := make(chan error, 1)

			left := track(t, func() {
				go func() {
					_, err := sshclient.NewProvider(sshclient.ProviderParams{})(ctx, spec)

					connected <- err
				}()
			})

			reading := func() bool {
				_, stacks := left.left()

				return strings.Contains(stacks, "os.Open")
			}

			require.Eventually(t, reading, eventually, poll)
			cancel(errShutdown)

			err := promptly(t, connected)
			require.ErrorIs(t, err, context.Canceled)
			require.ErrorIs(t, err, errShutdown)

			assert.True(t, reading(), "what's reading is left behind")

			accepted, _ := s.connections()
			assert.Zero(t, accepted, "nothing is dialled")
		})
	}
}

// blockingFile returns the path of a file that blocks whoever opens it until the test ends, as one on a network mount that
// hangs does.
func blockingFile(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "blocks")
	require.NoError(t, syscall.Mkfifo(path, 0o600))

	t.Cleanup(func() {
		pipe, err := os.OpenFile(path, os.O_RDWR, 0)
		require.NoError(t, err)

		// Whoever opens it again finds an empty file.
		require.NoError(t, os.Remove(path))
		require.NoError(t, os.WriteFile(path, nil, 0o600))
		require.NoError(t, pipe.Close())
	})

	return path
}

func TestConnectingDoesntWaitForTheConnectionToClose(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{silent: true})
	spec := s.spec(t)
	spec.ConnectTimeout = 100 * time.Millisecond

	closing := newGate()
	closing.shut()
	t.Cleanup(closing.open)

	began := time.Now()
	left := track(t, func() {
		err := refuse(t, spec, sshclient.WithDialContext(
			func(ctx context.Context, network, addr string) (net.Conn, error) {
				var d net.Dialer

				conn, err := d.DialContext(ctx, network, addr)

				return &blockedConn{Conn: conn, closing: closing}, err
			},
		))
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})

	assert.Less(t, time.Since(began), prompt)
	closing.open()
	left.requireNone(t)
	requireNoConnection(t, s)
}
