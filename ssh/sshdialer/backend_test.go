package sshdialer_test

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/ssh/sshclient"
	"go.saifmahmud.name/pkg/ssh/sshdialer"
	"go.saifmahmud.name/pkg/testing/dialertest"
)

// reconnected is the message of the record a reconnect logs.
const reconnected = "ssh connection made again"

// build returns the backend of the dialer private over cfg, logging to l, and closes it when the test ends.
func build(t *testing.T, cfg sshclient.Config, s sshdialer.Settings, l *logs) *sshdialer.Backend {
	t.Helper()

	p := sshdialer.Params{
		Provider: sshclient.NewProvider(sshclient.ProviderParams{Logger: l.logger()}),
		Logger:   l.logger(),
	}

	b, err := sshdialer.New("private", cfg, s, p)
	require.NoError(t, err)
	t.Cleanup(func() { _ = b.Close(context.WithoutCancel(t.Context())) })

	return b
}

// over returns the backend of the dialer private through s, and what it logs.
func over(t *testing.T, s *server) (*sshdialer.Backend, *logs) {
	t.Helper()

	l := &logs{}

	return build(t, s.config(t), sshdialer.Settings{}, l), l
}

// dial dials addr through b, requires a greeting, and closes the connection when the test ends.
func dial(t *testing.T, b dialer.Backend, addr string) net.Conn {
	t.Helper()

	conn, err := b.DialContext(t.Context(), "tcp", addr)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	requireGreeted(t, conn)

	return conn
}

// dialled is what a dial returned.
type dialled struct {
	conn net.Conn
	err  error
}

// dialling starts a dial of addr through b, and returns once it waits for the SSH connection, with a channel that gets
// what it returns.
func dialling(ctx context.Context, b dialer.Backend, addr string) <-chan dialled {
	done := make(chan dialled, 1)
	watched := watch(ctx)

	go func() {
		conn, err := b.DialContext(watched, "tcp", addr)

		done <- dialled{conn: conn, err: err}
	}()

	<-watched.waiting

	return done
}

// requireLost requires that conn is lost, as a client that uses it finds out.
func requireLost(t *testing.T, conn net.Conn) {
	t.Helper()

	_, err := conn.Read(make([]byte, 1))

	opErr, isOpErr := errors.AsType[*net.OpError](err)
	require.True(t, isOpErr, "%v", err)
	assert.Equal(t, "read", opErr.Op)
	require.ErrorIs(t, err, sshclient.ErrConnectionLost)
}

func TestBackendKeepsDialersContract(t *testing.T) {
	t.Parallel()

	dialertest.Conformance(t, func(t *testing.T) dialer.Backend {
		t.Helper()

		// The suite closes it itself.
		b, err := sshdialer.New("private", startServer(t).config(t), sshdialer.Settings{}, sshdialer.Params{
			Provider: sshclient.NewProvider(sshclient.ProviderParams{}),
		})
		require.NoError(t, err)

		return b
	})
}

func TestNewReportsEveryProblemWithItsSection(t *testing.T) {
	t.Parallel()

	_, err := sshdialer.New(
		"private",
		sshclient.Config{Addrs: []string{"bastion"}, User: "deploy"},
		sshdialer.Settings{},
		sshdialer.Params{},
	)

	problems, isProblems := errors.AsType[configvalidator.Errors](err)
	require.True(t, isProblems, "dialer puts them under the operator's key only as they are: %v", err)

	var keys []string

	for _, problem := range problems {
		p, isError := errors.AsType[*configvalidator.Error](problem)
		require.True(t, isError)

		keys = append(keys, p.Key)
	}

	assert.ElementsMatch(t, []string{"addrs[0]", "key", "known_hosts_file"}, keys)
	require.ErrorIs(t, err, sshclient.ErrInvalidAddress)
}

func TestBackendReachesWhatOnlyTheServerResolves(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.resolve("db.internal:5432", greeter(t))

	b, _ := over(t, s)

	accepted, _ := s.seen()
	assert.Zero(t, accepted, "building one opens nothing")

	conn := dial(t, b, "db.internal:5432")
	assert.Equal(t, "db.internal:5432", conn.RemoteAddr().String())
	dial(t, b, conn.RemoteAddr().String())
}

func TestBackendRefusesAServerWithAnotherKey(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	b := build(t, s.configKnowing(t, newKey(t)), sshdialer.Settings{}, &logs{})

	require.ErrorIs(t, b.Open(t.Context()), sshclient.ErrHostKeyChanged)
	assert.Zero(t, s.offered(), "no credentials were sent")
}

func TestDialsAtOnceShareOneConnection(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.answers.shut()

	b, _ := over(t, s)
	addr := greeter(t)

	var dials []<-chan dialled

	for range 10 {
		dials = append(dials, dialling(t.Context(), b, addr))
	}

	s.answers.open()

	for _, d := range dials {
		r := <-d
		require.NoError(t, r.err)
		requireGreeted(t, r.conn)
		require.NoError(t, r.conn.Close())
	}

	accepted, clients := s.seen()
	assert.Equal(t, 1, accepted)
	assert.Equal(t, 1, clients)
}

func TestImpatientDialLeavesTheAttemptToTheOthers(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.answers.shut()

	b, _ := over(t, s)
	addr := greeter(t)
	errImpatient := errors.New("lost patience")

	ctx, cancel := context.WithCancelCause(t.Context())
	first := dialling(ctx, b, addr)
	second := dialling(t.Context(), b, addr)

	cancel(errImpatient)

	r := <-first
	require.ErrorIs(t, r.err, context.Canceled)
	require.ErrorIs(t, r.err, errImpatient)
	require.ErrorContains(t, r.err, "waiting for the ssh connection")

	s.answers.open()

	r = <-second
	require.NoError(t, r.err)
	requireGreeted(t, r.conn)
	require.NoError(t, r.conn.Close())

	accepted, _ := s.seen()
	assert.Equal(t, 1, accepted, "the attempt went on")
}

func TestNextDialConnectsAgainAfterALoss(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	b, l := over(t, s)
	addr := greeter(t)

	idle := dial(t, b, addr)
	assert.Empty(t, l.reconnects(t), "the first connection isn't a reconnect")

	s.restart()
	requireLost(t, idle)

	n, err := idle.Write([]byte("x"))
	require.ErrorIs(t, err, sshclient.ErrConnectionLost)
	assert.Zero(t, n, "nothing was sent, so a client may try again")

	dial(t, b, addr)
	dial(t, b, addr)

	_, clients := s.seen()
	assert.Equal(t, 2, clients)

	records := l.reconnects(t)
	require.Len(t, records, 1)
	assert.Equal(t, "INFO", records[0]["level"])
	assert.Equal(t, "private", records[0]["dialer"])
	assert.Contains(t, records[0]["error"], sshclient.ErrConnectionLost.Error())
}

func TestNothingReconnectsByItself(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	addr := greeter(t)

	left := track(t, func() {
		b, _ := over(t, s)
		conn := dial(t, b, addr)

		requireLostAfter(t, s, conn)
		require.NoError(t, conn.Close())
	})

	left.requireNone(t)

	accepted, _ := s.seen()
	assert.Equal(t, 1, accepted)
}

func TestDialThatFindsTheConnectionLost(t *testing.T) {
	t.Parallel()

	t.Run("tries once more on a new one", func(t *testing.T) {
		t.Parallel()

		s := startServer(t)
		b, l := over(t, s)

		require.NoError(t, b.Open(t.Context()))
		s.dropAtForward(1)
		dial(t, b, greeter(t))

		_, clients := s.seen()
		assert.Equal(t, 2, clients)
		assert.Len(t, l.reconnects(t), 1)
	})

	t.Run("and no more than once", func(t *testing.T) {
		t.Parallel()

		s := startServer(t)
		b, _ := over(t, s)

		require.NoError(t, b.Open(t.Context()))
		s.dropAtForward(3)

		_, err := b.DialContext(t.Context(), "tcp", greeter(t))
		require.ErrorIs(t, err, sshclient.ErrConnectionLost)

		_, clients := s.seen()
		assert.Equal(t, 2, clients)
	})
}

func TestDialWhileTheServerIsDown(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	b, l := over(t, s)
	addr := greeter(t)

	idle := dial(t, b, addr)

	s.stop()
	requireLost(t, idle)

	for range 2 {
		_, err := b.DialContext(t.Context(), "tcp", addr)
		require.Error(t, err)
		require.ErrorContains(t, err, s.addr, "it says what it couldn't reach")
	}

	accepted, _ := s.seen()
	assert.Equal(t, 3, accepted, "each dial tried anew")

	s.start()
	dial(t, b, addr)

	assert.Len(t, l.reconnects(t), 1, "the failures in between aren't reconnects")
}

func TestAFailedAttemptIsSharedNotRepeated(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.answers.shut()

	b, _ := over(t, s)
	addr := greeter(t)

	var dials []<-chan dialled

	for range 10 {
		dials = append(dials, dialling(t.Context(), b, addr))
	}

	s.stop()

	first := (<-dials[0]).err
	require.ErrorContains(t, first, s.addr)

	for _, d := range dials[1:] {
		require.Equal(t, first, (<-d).err)
	}

	accepted, _ := s.seen()
	assert.Equal(t, 1, accepted)
}

func TestARotatedKeyIsUsedForTheNextConnection(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	l := &logs{}
	cfg := s.config(t)
	path := writeFile(t, "key", string(s.user.pem))
	require.NoError(t, cfg.Key.UnmarshalText([]byte("file://"+path)))

	b := build(t, cfg, sshdialer.Settings{}, l)
	addr := greeter(t)
	idle := dial(t, b, addr)

	rotated := newKey(t)
	s.accept(rotated)
	require.NoError(t, os.WriteFile(path, rotated.pem, 0o600))
	dial(t, b, addr)

	s.restart()
	requireLost(t, idle)
	dial(t, b, addr)

	_, clients := s.seen()
	assert.Equal(t, 2, clients)
}

func TestASilentServerIsLostWithinTwoKeepalives(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	l := &logs{}
	b := build(t, s.config(t), sshdialer.Settings{KeepAliveInterval: 2 * time.Second}, l)
	addr := greeter(t)
	idle := dial(t, b, addr)

	s.answers.shut()
	requireLost(t, idle)

	s.answers.open()
	dial(t, b, addr)
	require.NotEmpty(t, l.reconnects(t))
	assert.Contains(t, l.reconnects(t)[0]["error"], "no answer to a keepalive within 2s")
}

func TestCloseEndsEverything(t *testing.T) {
	t.Parallel()

	t.Run("an attempt under way", func(t *testing.T) {
		t.Parallel()

		s := startServer(t)
		s.answers.shut()

		addr := greeter(t)

		left := track(t, func() {
			// Only the close can end it within the test.
			b := build(t, s.config(t), sshdialer.Settings{ConnectTimeout: time.Hour}, &logs{})
			d := dialling(t.Context(), b, addr)

			ctx, cancel := context.WithTimeout(t.Context(), eventually)
			defer cancel()

			require.NoError(t, b.Close(ctx))
			require.ErrorIs(t, (<-d).err, dialer.ErrClosed)

			_, err := b.DialContext(t.Context(), "tcp", addr)
			require.ErrorIs(t, err, dialer.ErrClosed)
			require.ErrorIs(t, b.Open(t.Context()), dialer.ErrClosed)
		})

		left.requireNone(t)

		accepted, _ := s.seen()
		assert.LessOrEqual(t, accepted, 1, "a dial after the close tries nothing")
	})

	t.Run("the connection and what goes through it", func(t *testing.T) {
		t.Parallel()

		s := startServer(t)
		addr := greeter(t)

		left := track(t, func() {
			b, l := over(t, s)
			conn := dial(t, b, addr)

			require.NoError(t, b.Close(t.Context()))

			_, err := conn.Read(make([]byte, 1))
			require.ErrorIs(t, err, sshclient.ErrClosed)
			require.NoError(t, conn.Close())
			assert.Empty(t, l.reconnects(t))
		})

		left.requireNone(t)
	})

	t.Run("by the time its context does", func(t *testing.T) {
		t.Parallel()

		stuck := make(chan struct{})
		b, err := sshdialer.New("private", startServer(t).config(t), sshdialer.Settings{}, sshdialer.Params{
			Provider: func(context.Context, sshclient.Spec, ...sshclient.Option) (*sshclient.Client, error) {
				<-stuck

				return nil, errors.New("too late")
			},
		})
		require.NoError(t, err)

		d := dialling(t.Context(), b, "db.internal:5432")

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.ErrorIs(t, b.Close(ctx), context.Canceled)

		close(stuck)
		require.ErrorIs(t, (<-d).err, dialer.ErrClosed)
		require.NoError(t, b.Close(t.Context()), "what it waited for has ended since")
	})
}

func TestNoSecretIsLoggedOrReturned(t *testing.T) {
	t.Parallel()

	const passphrase = "open-sesame-4242"

	s := startServer(t)
	l := &logs{}
	cfg := s.config(t)
	secret := strings.Split(string(s.user.pem), "\n")[2]

	b := build(t, cfg, sshdialer.Settings{}, l)
	addr := greeter(t)

	var errs []error

	for range 2 {
		requireLostAfter(t, s, dial(t, b, addr))
	}

	s.accept(newKey(t))

	_, err := b.DialContext(t.Context(), "tcp", addr)
	errs = append(errs, err)

	cfg.Passphrase = configvalue.Literal(passphrase)
	errs = append(errs, build(t, cfg, sshdialer.Settings{}, l).Open(t.Context()))

	cfg.Key = configvalue.Literal([]byte(secret))
	cfg.Passphrase = configvalue.String{}
	errs = append(errs, build(t, cfg, sshdialer.Settings{}, l).Open(t.Context()))

	text := l.String()
	require.Contains(t, text, reconnected)

	for _, failure := range errs {
		require.Error(t, failure)
	}

	text += errors.Join(errs...).Error()

	assert.NotContains(t, text, secret)
	assert.NotContains(t, text, passphrase)
}

// requireLostAfter restarts s, and requires that conn is lost.
func requireLostAfter(t *testing.T, s *server, conn net.Conn) {
	t.Helper()

	s.restart()
	requireLost(t, conn)
}
