package socks5dialer_test

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/socks5/socks5dialer"
	"go.saifmahmud.name/pkg/testing/dialertest"
)

// build returns the backend of the dialer private over cfg, and closes it when the test ends.
func build(t *testing.T, cfg socks5dialer.Config) *socks5dialer.Backend {
	t.Helper()

	b, err := socks5dialer.New("private", cfg, socks5dialer.Params{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = b.Close(context.WithoutCancel(t.Context())) })

	return b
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

func TestBackendKeepsDialersContract(t *testing.T) {
	t.Parallel()

	dialertest.Conformance(t, func(t *testing.T) dialer.Backend {
		t.Helper()

		// The suite closes it itself.
		b, err := socks5dialer.New("private", socks5dialer.Config{Addr: startProxy(t).addr}, socks5dialer.Params{})
		require.NoError(t, err)

		return b
	})
}

func TestBackendLeavesNamesToTheProxy(t *testing.T) {
	t.Parallel()

	p := startProxy(t)
	b := build(t, socks5dialer.Config{Addr: p.addr})
	addr := net.JoinHostPort("db.internal", greeter(t))

	accepted, _ := p.connections()
	assert.Zero(t, accepted, "building one opens nothing")

	conn := dial(t, b, addr)
	assert.Equal(t, []string{"db.internal"}, p.names())
	assert.Equal(t, addr, conn.RemoteAddr().String())
	assert.Equal(t, "tcp", conn.RemoteAddr().Network())
	dial(t, b, conn.RemoteAddr().String())
}

func TestBackendsConnectionsKeepTheirSocket(t *testing.T) {
	t.Parallel()

	conn := dial(
		t,
		build(t, socks5dialer.Config{Addr: startProxy(t).addr}),
		net.JoinHostPort("db.internal", greeter(t)),
	)

	sysConn, hasSocket := conn.(syscall.Conn)
	require.True(t, hasSocket, "database drivers look at it before they reuse a connection")

	raw, err := sysConn.SyscallConn()
	require.NoError(t, err)

	looked := false

	require.NoError(t, raw.Control(func(uintptr) { looked = true }))
	assert.True(t, looked)
}

func TestBackendSaysWhyTheProxyRefused(t *testing.T) {
	t.Parallel()

	p := startProxy(t)
	b := build(t, socks5dialer.Config{Addr: p.addr})

	p.refuse("secrets.internal")

	_, err := b.DialContext(t.Context(), "tcp", "secrets.internal:5432")
	require.ErrorContains(t, err, p.addr)
	require.ErrorContains(t, err, "secrets.internal:5432")
	require.ErrorContains(t, err, "connection not allowed by ruleset")

	dial(t, b, net.JoinHostPort("db.internal", greeter(t)))
}

func TestBackendOffersNoCredentialsWithoutAUser(t *testing.T) {
	t.Parallel()

	addr, sent := silent(t)
	b := build(t, socks5dialer.Config{Addr: addr})
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan struct{})

	go func() {
		defer close(ended)

		_, _ = b.DialContext(ctx, "tcp", "db.internal:5432")
	}()

	assert.Equal(t, []byte{5, 1, 0}, <-sent, "version 5, and one way to authenticate, which is not to")
	cancel()
	<-ended

	p := startProxy(t, "app", "s3cret")

	_, err := build(t, socks5dialer.Config{Addr: p.addr}).DialContext(t.Context(), "tcp", "db.internal:5432")
	require.ErrorContains(t, err, "no acceptable authentication methods")
}

func TestBackendReadsARotatedPassword(t *testing.T) {
	t.Parallel()

	p := startProxy(t, "app", "first-s3cret")
	path := writePassword(t, "first-s3cret\n")

	var l logs

	b, err := socks5dialer.NewRereading("private",
		socks5dialer.Config{Addr: p.addr, User: "app", Password: passwordFile(t, path)},
		socks5dialer.Params{Logger: l.logger()}, time.Nanosecond)
	require.NoError(t, err)

	addr := net.JoinHostPort("db.internal", greeter(t))
	dial(t, b, addr)

	p.rotate("second-s3cret")

	_, err = b.DialContext(t.Context(), "tcp", addr)
	require.ErrorContains(t, err, "authentication failed")
	assert.NotContains(t, err.Error(), "s3cret")

	require.NoError(t, os.WriteFile(path, []byte("second-s3cret\n"), 0o600))
	dial(t, b, addr)

	assert.Contains(t, l.String(), "socks5 password reloaded")
	assert.Contains(t, l.String(), `"dialer":"private"`)
	assert.NotContains(t, l.String(), "s3cret")
}

// passwordFile returns a password an operator gives as the file at path.
func passwordFile(t *testing.T, path string) configvalue.String {
	t.Helper()

	var password configvalue.String

	require.NoError(t, password.UnmarshalText([]byte("file://"+path)))

	return password
}

func TestBadRotationKeepsTheLastGoodPassword(t *testing.T) {
	t.Parallel()

	p := startProxy(t, "app", "first-s3cret")
	path := writePassword(t, "first-s3cret")

	var l logs

	b, err := socks5dialer.NewRereading("private",
		socks5dialer.Config{Addr: p.addr, User: "app", Password: passwordFile(t, path)},
		socks5dialer.Params{Logger: l.logger()}, time.Nanosecond)
	require.NoError(t, err)

	addr := net.JoinHostPort("db.internal", greeter(t))

	// As a file is while it's being replaced, and one whose writer put something else in it.
	for _, bad := range []string{"", "\n", strings.Repeat("s3cret", 50)} {
		require.NoError(t, os.WriteFile(path, []byte(bad), 0o600))
		dial(t, b, addr)
	}

	assert.Contains(t, l.String(), "rejecting socks5 password, keeping the last good one")
	assert.Contains(t, l.String(), socks5dialer.ErrInvalidPassword.Error())
	assert.NotContains(t, l.String(), "s3cret")

	p.rotate("second-s3cret")
	require.NoError(t, os.WriteFile(path, []byte("second-s3cret"), 0o600))
	dial(t, b, addr)
}

func TestNewRefusesAPasswordSOCKS5HasNoRoomFor(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("p", 256)

	for name, password := range map[string]configvalue.String{
		"too long":              configvalue.Literal(long),
		"a file that's too big": passwordFile(t, writePassword(t, long)),
		"an empty file":         passwordFile(t, writePassword(t, "")),
		"a file with a newline": passwordFile(t, writePassword(t, "\n")),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := socks5dialer.New("private",
				socks5dialer.Config{Addr: "vpn.internal:1080", User: "app", Password: password}, socks5dialer.Params{})

			problem, isError := errors.AsType[*configvalidator.Error](err)
			require.True(t, isError, "%v", err)
			assert.Equal(t, "password", problem.Key)
			require.ErrorIs(t, err, socks5dialer.ErrInvalidPassword)
			assert.NotContains(t, err.Error(), "pp", "it never holds the password")
			assert.NotContains(t, err.Error(), "256", "or says how long it is")
		})
	}

	longest := long[1:]
	p := startProxy(t, "app", longest)

	dial(t, build(t, socks5dialer.Config{Addr: p.addr, User: "app", Password: configvalue.Literal(longest)}),
		net.JoinHostPort("db.internal", greeter(t)))
}

func TestNewReportsEveryProblemWithItsSection(t *testing.T) {
	t.Parallel()

	_, err := socks5dialer.New(
		"private",
		socks5dialer.Config{Password: configvalue.Literal("s3cret")},
		socks5dialer.Params{},
	)

	found, isErrors := errors.AsType[configvalidator.Errors](err)
	require.True(t, isErrors, "dialer puts them under the operator's key only as they are: %v", err)
	assert.Len(t, found, 2)
	assert.NotContains(t, err.Error(), "s3cret")

	missing := t.TempDir() + "/missing"

	_, err = socks5dialer.New(
		"private",
		socks5dialer.Config{Addr: "vpn.internal:1080", User: "app", Password: passwordFile(t, missing)},
		socks5dialer.Params{},
	)

	problem, isError := errors.AsType[*configvalidator.Error](err)
	require.True(t, isError, "%v", err)
	assert.Equal(t, "password", problem.Key)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.ErrorContains(t, err, missing)
}

func TestOpenProvesTheProxyIsThere(t *testing.T) {
	t.Parallel()

	p := startProxy(t, "app", "s3cret")

	require.NoError(t, build(t, socks5dialer.Config{Addr: p.addr}).Open(t.Context()), "it says nothing of credentials")

	// The proxy can take a moment to hear of either.
	require.Eventually(t, func() bool {
		accepted, open := p.connections()

		return accepted == 1 && open == 0
	}, eventually, poll, "it opens a connection and closes it")

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, ln.Close())

	require.ErrorContains(
		t,
		build(t, socks5dialer.Config{Addr: ln.Addr().String()}).Open(t.Context()),
		ln.Addr().String(),
	)
}

func TestDialEndsWithItsContext(t *testing.T) {
	t.Parallel()

	addr, sent := silent(t)
	b := build(t, socks5dialer.Config{Addr: addr})
	ctx, cancel := context.WithCancelCause(t.Context())

	go func() {
		<-sent
		cancel(errImpatient)
	}()

	_, err := b.DialContext(ctx, "tcp", "db.internal:5432")
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, errImpatient)
	require.ErrorContains(t, err, addr, "it says what it was waiting for")

	_, isNetErr := errors.AsType[net.Error](err)
	assert.False(t, isNetErr, "nobody set a time, so a client mustn't take it for a timeout")
}

// early is a context whose deadline comes before its end, as its timer can go off after a connection's with the same
// deadline.
type early struct{ context.Context }

// Deadline returns a time well before the context ends.
func (e early) Deadline() (time.Time, bool) {
	deadline, bounded := e.Context.Deadline()

	return deadline.Add(-200 * time.Millisecond), bounded
}

func TestDialPastItsDeadline(t *testing.T) {
	t.Parallel()

	addr, _ := silent(t)
	b := build(t, socks5dialer.Config{Addr: addr})

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()

	_, err := b.DialContext(early{ctx}, "tcp", "db.internal:5432")
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestConnectionOutlivesItsDialsContext(t *testing.T) {
	t.Parallel()

	b := build(t, socks5dialer.Config{Addr: startProxy(t).addr})

	ctx, cancel := context.WithTimeout(t.Context(), eventually)

	conn, err := b.DialContext(ctx, "tcp", net.JoinHostPort("db.internal", greeter(t)))
	require.NoError(t, err)

	defer conn.Close()

	cancel()
	requireGreeted(t, conn)

	_, err = io.WriteString(conn, "echo")
	require.NoError(t, err)

	got := make([]byte, 4)

	_, err = io.ReadFull(conn, got)
	require.NoError(t, err)
	assert.Equal(t, "echo", string(got))
}

func TestCloseEndsADialUnderWayAndLeavesConnections(t *testing.T) {
	t.Parallel()

	addr, sent := silent(t)
	b := build(t, socks5dialer.Config{Addr: addr})
	ended := make(chan error, 1)

	go func() {
		_, err := b.DialContext(t.Context(), "tcp", "db.internal:5432")

		ended <- err
	}()

	<-sent
	require.NoError(t, b.Close(t.Context()))
	require.ErrorIs(t, <-ended, dialer.ErrClosed)

	b = build(t, socks5dialer.Config{Addr: startProxy(t).addr})

	conn, err := b.DialContext(t.Context(), "tcp", net.JoinHostPort("db.internal", greeter(t)))
	require.NoError(t, err)

	defer conn.Close()

	require.NoError(t, b.Close(t.Context()))
	requireGreeted(t, conn)
}

func TestClosedBackendTriesNothing(t *testing.T) {
	t.Parallel()

	p := startProxy(t)
	b := build(t, socks5dialer.Config{Addr: p.addr})
	addr := net.JoinHostPort("db.internal", greeter(t))

	require.NoError(t, b.Close(t.Context()))

	// Often, since something that only ends what's under way is beaten to it now and then.
	for range 100 {
		_, err := b.DialContext(t.Context(), "tcp", addr)
		require.ErrorIs(t, err, dialer.ErrClosed)
		require.ErrorIs(t, b.Open(t.Context()), dialer.ErrClosed)
	}

	accepted, _ := p.connections()
	assert.Zero(t, accepted)
}
