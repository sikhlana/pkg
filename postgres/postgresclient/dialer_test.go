package postgresclient_test

import (
	"context"
	"crypto/x509"
	"errors"
	"maps"
	"net"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/postgres/postgresclient"
)

// farSide is a dialer's backend whose far side is a network of its own: the addresses in hosts are the only ones there,
// under names that resolve nowhere else, each standing for a server of the test's. Its connections report the name they
// were dialled under. It counts its dials by address, so a connection that doesn't go through it either fails or goes
// uncounted.
type farSide struct {
	hosts map[string]string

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

	return &farConn{Conn: conn, addr: farAddr(addr)}, nil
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

	addr farAddr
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

// privately returns cfg for the server at host, on the far side of the dialer named private.
func privately(cfg postgresclient.Config, host string) postgresclient.Config {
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
	cfg := postgresclient.Config{
		User: "app", Dialer: "privat", Pool: postgresclient.PoolConfig{MaxConns: -1},
	}

	_, err := postgresclient.NewProvider(postgresclient.ProviderParams{Dialers: through(t, far)})(
		postgresclient.Spec{Config: cfg})

	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	require.ErrorContains(t, err, `dialer: unknown dialer: "privat"; defined: private`)
	assert.ElementsMatch(t, []string{"host", "pool.max_conns", "dialer"}, keys(t, err))

	cfg = postgresclient.Config{
		Host: "db.invalid", User: "app", Dialer: "privat", Pool: postgresclient.PoolConfig{MinIdleConns: 2},
	}

	_, err = postgresclient.NewProvider(postgresclient.ProviderParams{Dialers: through(t, far)})(
		postgresclient.Spec{Config: cfg})

	assert.Equal(t, []string{"dialer"}, keys(t, err))
	assert.Empty(t, far.dialled())
}

func TestDialerNamedInAnAppWithNone(t *testing.T) {
	t.Parallel()

	_, err := postgresclient.NewProvider(postgresclient.ProviderParams{})(
		postgresclient.Spec{Config: postgresclient.Config{Host: "db.invalid", User: "app", Dialer: "private"}})

	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	assert.ErrorContains(t, err, `dialer: unknown dialer: "private"`)
}

func TestPoolWithNoDialerLeavesDiallingToPgx(t *testing.T) {
	t.Parallel()

	// What pgx dials and resolves with when it's left to.
	own, err := pgxpool.ParseConfig("host=db.invalid connect_timeout=0")
	require.NoError(t, err)

	funcs := func(c *pgxpool.Config) []uintptr {
		return []uintptr{
			reflect.ValueOf(c.ConnConfig.DialFunc).Pointer(), reflect.ValueOf(c.ConnConfig.LookupFunc).Pointer(),
		}
	}

	params := postgresclient.ProviderParams{Dialers: through(t, &farSide{})}
	cfg := postgresclient.Config{Host: "db.invalid", User: "app"}

	assert.Equal(t, funcs(own), funcs(build(t, params, cfg).Config()))

	dialled := funcs(build(t, params, privately(cfg, "db.invalid")).Config())
	assert.NotEqual(t, funcs(own)[0], dialled[0], "which a dialer replaces")
	assert.NotEqual(t, funcs(own)[1], dialled[1])
}

func TestPostgresThroughADialer(t *testing.T) {
	t.Parallel()

	srv := startServer(t)

	t.Run("query", func(t *testing.T) {
		t.Parallel()

		far := &farSide{hosts: map[string]string{"db.invalid:5432": srv.addr()}}
		pool := build(t, postgresclient.ProviderParams{Dialers: through(t, far)}, privately(srv.config(), "db.invalid"))

		var got string

		require.NoError(t, pool.QueryRow(t.Context(), "SELECT current_database()").Scan(&got))
		assert.Equal(t, "orders", got)
		assert.Equal(t, map[string]int{"db.invalid:5432": 1}, far.dialled())
	})

	t.Run("cancelled query", func(t *testing.T) {
		t.Parallel()

		far := &farSide{hosts: map[string]string{"db.invalid:5432": srv.addr()}}
		pool := build(t, postgresclient.ProviderParams{Dialers: through(t, far)}, privately(srv.config(), "db.invalid"))

		// The server lists the query by this text, and a query that looks for it holds it only as an argument.
		const query = "SELECT pg_sleep(30) AS cancelled_through_a_dialer"

		running := func() int {
			var n int

			require.NoError(t, build(t, postgresclient.ProviderParams{}, srv.config()).QueryRow(t.Context(),
				"SELECT count(*) FROM pg_stat_activity WHERE state = 'active' AND query = $1", query).Scan(&n))

			return n
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		ended := make(chan error, 1)

		go func() {
			_, err := pool.Exec(ctx, query)

			ended <- err
		}()

		require.Eventually(t, func() bool { return running() == 1 }, 10*time.Second, 50*time.Millisecond,
			"the server runs the query")

		cancel()

		start := time.Now()

		require.ErrorIs(t, <-ended, context.Canceled)
		assert.Less(t, time.Since(start), 5*time.Second)
		assert.Eventually(t, func() bool { return running() == 0 }, 10*time.Second, 50*time.Millisecond,
			"the server still runs the query")
	})

	t.Run("query that outlasts its context", func(t *testing.T) {
		t.Parallel()

		far := &farSide{hosts: map[string]string{"db.invalid:5432": srv.addr()}}
		pool := build(t, postgresclient.ProviderParams{Dialers: through(t, far)}, privately(srv.config(), "db.invalid"))

		require.NoError(t, pool.Ping(t.Context()))

		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()

		start := time.Now()
		_, err := pool.Exec(ctx, "SELECT pg_sleep(30)")

		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, time.Since(start), 5*time.Second)
	})

	t.Run("named client", func(t *testing.T) {
		t.Parallel()

		far := &farSide{hosts: map[string]string{"db.invalid:5432": srv.addr()}}

		var got pools

		app := fxtest.New(t,
			postgresclient.Module,
			postgresclient.ProvideClient("orders", func() postgresclient.Spec {
				return postgresclient.Spec{Config: privately(srv.config(), "db.invalid")}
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
		assert.Equal(t, map[string]int{"db.invalid:5432": 1}, far.dialled())

		app.RequireStop()
	})
}

// assertVerifiesHosts checks that a pool on the far side verifies srv's certificate, which carries db.invalid, under the
// host in its config.
func assertVerifiesHosts(t *testing.T, srv server, cfg postgresclient.Config) {
	t.Helper()

	far := &farSide{hosts: map[string]string{"db.invalid:5432": srv.addr(), "other.invalid:5432": srv.addr()}}
	params := postgresclient.ProviderParams{Dialers: through(t, far)}

	require.NoError(t, build(t, params, privately(cfg, "db.invalid")).Ping(t.Context()))
	assert.Equal(t, map[string]int{"db.invalid:5432": 1}, far.dialled())

	err := build(t, params, privately(cfg, "other.invalid")).Ping(t.Context())

	hostErr, isHostErr := errors.AsType[x509.HostnameError](err)
	require.True(t, isHostErr, "%v", err)
	assert.Equal(t, "other.invalid", hostErr.Host)
}
