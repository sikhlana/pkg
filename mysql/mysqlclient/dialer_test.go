package mysqlclient_test

import (
	"context"
	"crypto/x509"
	"database/sql"
	"errors"
	"maps"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/mysql/mysqlclient"
)

// farSide is a dialer's backend whose far side is a network of its own: the addresses in hosts are the only ones there,
// under names that resolve nowhere else, each standing for a server of the test's. Its connections have no socket of
// their own, as one that shares a tunnel hasn't, and report the name they were dialled under. It counts its dials by
// address, so a connection that doesn't go through it either fails or goes uncounted.
type farSide struct {
	hosts map[string]string

	// deadlines counts the read deadlines its connections are given, which the driver sets none of by default.
	deadlines atomic.Int32

	mu    sync.Mutex
	dials map[string]int
}

func (*farSide) Open(context.Context) error { return nil }

func (*farSide) Close(context.Context) error { return nil }

func (f *farSide) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	f.mu.Lock()

	if f.dials == nil {
		f.dials = map[string]int{}
	}

	f.dials[addr]++
	server, known := f.hosts[addr]
	f.mu.Unlock()

	if !known {
		return nil, &net.DNSError{Err: "no such host on the far side", Name: addr, IsNotFound: true}
	}

	conn, err := (&net.Dialer{}).DialContext(ctx, network, server)
	if err != nil {
		return nil, err
	}

	return &farConn{Conn: conn, addr: farAddr(addr), deadlines: &f.deadlines}, nil
}

// dialled returns how often each address was dialled.
func (f *farSide) dialled() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return maps.Clone(f.dials)
}

// farConn is a connection to a server on the far side.
type farConn struct {
	net.Conn

	addr      farAddr
	deadlines *atomic.Int32
}

func (c *farConn) SetReadDeadline(at time.Time) error {
	c.deadlines.Add(1)

	return c.Conn.SetReadDeadline(at)
}

func (c *farConn) RemoteAddr() net.Addr { return c.addr }

// farAddr is an address on the far side.
type farAddr string

func (farAddr) Network() string { return "tcp" }

func (a farAddr) String() string { return string(a) }

// through returns an app's dialers, one named private over b.
func through(t *testing.T, b dialer.Backend) *dialer.Dialers {
	t.Helper()

	dialers, err := dialer.New(dialer.Params{
		Lifecycle: fxtest.NewLifecycle(t),
		Backends:  map[string]dialer.Backend{"private": b},
	})
	require.NoError(t, err)

	return dialers
}

// silent is a dialer's backend that never answers.
type silent struct{ farSide }

func (*silent) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	<-ctx.Done()

	return nil, ctx.Err()
}

// privately returns cfg for the server at host, on the far side of the dialer named private.
func privately(cfg mysqlclient.Config, host string) mysqlclient.Config {
	cfg.Host, cfg.Port, cfg.Dialer = host, 0, "private"

	return cfg
}

// addr returns the address the test process reaches the server on.
func (s server) addr() string {
	return net.JoinHostPort(s.host, strconv.Itoa(s.port))
}

func TestDialerThatIsntThereFailsTheBuildWithTheOtherProblems(t *testing.T) {
	t.Parallel()

	far := &farSide{}
	cfg := mysqlclient.Config{Dialer: "privat", Pool: mysqlclient.PoolConfig{MaxConns: -1}}

	_, err := mysqlclient.NewProvider(mysqlclient.ProviderParams{Dialers: through(t, far)})(
		mysqlclient.Spec{Config: cfg})

	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	require.ErrorContains(t, err, `dialer: unknown dialer: "privat"; defined: private`)
	assert.ElementsMatch(t, []string{"host", "pool.max_conns", "dialer"}, keys(t, err))

	_, err = mysqlclient.NewProvider(mysqlclient.ProviderParams{Dialers: through(t, far)})(
		mysqlclient.Spec{Config: mysqlclient.Config{Host: "db.invalid", Dialer: "privat"}})

	assert.Equal(t, []string{"dialer"}, keys(t, err))
	assert.Empty(t, far.dialled())
}

func TestDialerNamedInAnAppWithNone(t *testing.T) {
	t.Parallel()

	_, err := mysqlclient.NewProvider(mysqlclient.ProviderParams{})(
		mysqlclient.Spec{Config: mysqlclient.Config{Host: "db.invalid", Dialer: "private"}})

	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	assert.ErrorContains(t, err, `dialer: unknown dialer: "private"`)
}

func TestPoolWithNoDialerLeavesDiallingToTheDriver(t *testing.T) {
	t.Parallel()

	cfg, err := mysqlclient.DriverConfig(mysqlclient.Spec{Config: mysqlclient.Config{Host: "db.invalid"}})
	require.NoError(t, err)

	assert.Nil(t, cfg.DialFunc)
}

func TestDialerThatNeverAnswersEndsAtTheConnectTimeout(t *testing.T) {
	t.Parallel()

	db := buildSpec(t, mysqlclient.ProviderParams{Dialers: through(t, &silent{})}, mysqlclient.Spec{
		Config:         privately(mysqlclient.Config{}, "db.invalid"),
		ConnectTimeout: 200 * time.Millisecond,
	})

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	err := db.PingContext(ctx)

	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.ErrorContains(t, err, "dialer private")
	assert.NoError(t, ctx.Err(), "the connect timeout ended the attempt, not the caller's context")
}

func TestMySQLThroughADialer(t *testing.T) {
	t.Parallel()

	srv := startServer(t)

	t.Run("query", func(t *testing.T) {
		t.Parallel()

		far := &farSide{hosts: map[string]string{"db.invalid:3306": srv.addr()}}
		db := build(t, mysqlclient.ProviderParams{Dialers: through(t, far)}, privately(srv.config(), "db.invalid"))

		var got string

		require.NoError(t, db.QueryRowContext(t.Context(), "SELECT DATABASE()").Scan(&got))
		assert.Equal(t, "orders", got)
		assert.Equal(t, map[string]int{"db.invalid:3306": 1}, far.dialled())
	})

	t.Run("queries one after another", func(t *testing.T) {
		t.Parallel()

		far := &farSide{hosts: map[string]string{"db.invalid:3306": srv.addr()}}
		db := build(t, mysqlclient.ProviderParams{Dialers: through(t, far)}, privately(srv.config(), "db.invalid"))

		for range 20 {
			exec(t, db, "SELECT 1")
		}

		assert.Equal(t, map[string]int{"db.invalid:3306": 1}, far.dialled())
		assert.Zero(t, far.deadlines.Load(), "a connection that was just in use is taken for a good one")
	})

	t.Run("idle connections", func(t *testing.T) {
		t.Parallel()

		assertReplacesLostConnections(t, srv, srv.config())
	})

	t.Run("named client", func(t *testing.T) {
		t.Parallel()

		far := &farSide{hosts: map[string]string{"db.invalid:3306": srv.addr()}}

		var got pools

		app := fxtest.New(t,
			mysqlclient.Module,
			mysqlclient.ProvideClient("orders", func() mysqlclient.Spec {
				return mysqlclient.Spec{Config: privately(srv.config(), "db.invalid")}
			}),
			fx.Populate(&got),
			dialer.Module,
			dialer.ProvideBackend("far", func() func(string, struct{}) *farSide {
				return func(string, struct{}) *farSide { return far }
			}),
			dialer.ProvideConfig(func() dialer.Config[struct{}] { return dialer.Config[struct{}]{"private": {}} }),
		)
		app.RequireStart()

		exec(t, got.Orders, "SELECT 1")
		assert.Equal(t, map[string]int{"db.invalid:3306": 1}, far.dialled())

		app.RequireStop()
	})
}

// assertReplacesLostConnections checks that a pool on the far side keeps the idle connections that still work, and that
// no query fails on the ones srv has closed.
func assertReplacesLostConnections(t *testing.T, srv server, cfg mysqlclient.Config) {
	t.Helper()

	const (
		idle = 5

		// A connection is checked once it has been idle for a second.
		longEnough = 1100 * time.Millisecond
	)

	far := &farSide{hosts: map[string]string{"db.invalid:3306": srv.addr()}}
	db := build(t, mysqlclient.ProviderParams{Dialers: through(t, far)}, privately(cfg, "db.invalid"))
	admin := build(t, mysqlclient.ProviderParams{}, srv.config())

	first := connectionIDs(t, db, idle)

	time.Sleep(longEnough)
	assert.ElementsMatch(t, first, connectionIDs(t, db, idle), "the connections that still work are used again")
	assert.Equal(t, map[string]int{"db.invalid:3306": idle}, far.dialled())

	for _, id := range first {
		exec(t, admin, "KILL "+strconv.Itoa(id))
	}

	time.Sleep(longEnough)

	for _, id := range connectionIDs(t, db, idle) {
		assert.NotContains(t, first, id, "a connection the server closed is replaced")
	}

	assert.Equal(t, map[string]int{"db.invalid:3306": 2 * idle}, far.dialled())
}

// connectionIDs runs a query on each of n of db's connections at once, and returns the server's IDs for them.
func connectionIDs(t *testing.T, db *sql.DB, n int) []int {
	t.Helper()

	ids, conns := make([]int, n), make([]*sql.Conn, n)

	for i := range conns {
		conn, err := db.Conn(t.Context())
		require.NoError(t, err)

		conns[i] = conn

		require.NoError(t, conn.QueryRowContext(t.Context(), "SELECT CONNECTION_ID()").Scan(&ids[i]))
	}

	for _, conn := range conns {
		require.NoError(t, conn.Close())
	}

	return ids
}

// assertVerifiesHosts checks that a pool on the far side verifies srv's certificate, which carries db.invalid, under the
// host in its config.
func assertVerifiesHosts(t *testing.T, srv server, cfg mysqlclient.Config) {
	t.Helper()

	far := &farSide{hosts: map[string]string{"db.invalid:3306": srv.addr(), "other.invalid:3306": srv.addr()}}
	params := mysqlclient.ProviderParams{Dialers: through(t, far)}

	require.NoError(t, build(t, params, privately(cfg, "db.invalid")).PingContext(t.Context()))
	assert.Equal(t, map[string]int{"db.invalid:3306": 1}, far.dialled())

	err := build(t, params, privately(cfg, "other.invalid")).PingContext(t.Context())

	hostErr, isHostErr := errors.AsType[x509.HostnameError](err)
	require.True(t, isHostErr, "%v", err)
	assert.Equal(t, "other.invalid", hostErr.Host)
}
