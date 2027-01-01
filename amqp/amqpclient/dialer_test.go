package amqpclient_test

import (
	"context"
	"maps"
	"net"
	"reflect"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	tcrabbitmq "github.com/testcontainers/testcontainers-go/modules/rabbitmq"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/dialer"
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

// privately returns spec for the brokers at addrs, on the far side of the dialer named private.
func privately(spec amqpclient.Spec, addrs ...string) amqpclient.Spec {
	spec.Config.Addrs, spec.Config.Dialer = addrs, "private"

	return spec
}

func TestDialerThatIsntThereFailsTheBuildWithTheOtherProblems(t *testing.T) {
	t.Parallel()

	far := &farSide{}
	provider := amqpclient.NewProvider(amqpclient.ProviderParams{Dialers: through(t, far)})

	_, err := provider(amqpclient.Spec{Config: amqpclient.Config{Addrs: []string{"broker.invalid"}, Dialer: "privat"}})

	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	require.ErrorContains(t, err, `dialer: unknown dialer: "privat"; defined: private`)
	assert.ElementsMatch(t, []string{"addrs[0]", "user", "dialer"}, keys(t, err))

	_, err = provider(amqpclient.Spec{
		Config: amqpclient.Config{Addrs: []string{"broker.invalid:5672"}, User: "app", Dialer: "privat"},
	})

	assert.Equal(t, []string{"dialer"}, keys(t, err))
	assert.Empty(t, far.dialled())
}

func TestDialerNamedInAnAppWithNone(t *testing.T) {
	t.Parallel()

	_, err := amqpclient.NewProvider(amqpclient.ProviderParams{})(amqpclient.Spec{
		Config: amqpclient.Config{Addrs: []string{"broker.invalid:5672"}, User: "app", Dialer: "private"},
	})

	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	assert.ErrorContains(t, err, `dialer: unknown dialer: "private"`)
}

func TestConnectionWithNoDialerDialsAsItDidBefore(t *testing.T) {
	t.Parallel()

	own := reflect.ValueOf((&net.Dialer{}).DialContext).Pointer()

	assert.Equal(t, own, reflect.ValueOf(amqpclient.DialWith(nil)).Pointer(), "net.Dialer's own")

	d, err := through(t, &farSide{}).Dialer("private")
	require.NoError(t, err)
	assert.NotEqual(t, own, reflect.ValueOf(amqpclient.DialWith(d)).Pointer(), "which a dialer replaces")
}

func TestRabbitMQThroughADialer(t *testing.T) {
	t.Parallel()

	b := startBroker(t, tcrabbitmq.DefaultAMQPPort)

	t.Run("reconnects after a forced close", func(t *testing.T) {
		t.Parallel()

		b.addUser(t, "tunnelled", "tunnelled-s3cret")

		far := &farSide{hosts: map[string]string{"broker.invalid:5672": b.addr}}
		conn := build(t, amqpclient.ProviderParams{Dialers: through(t, far)},
			privately(b.spec("tunnelled", "tunnelled-s3cret"), "down.invalid:5672", "broker.invalid:5672"))
		first := b.connected(t, "tunnelled")

		assert.Equal(t, map[string]int{"down.invalid:5672": 1, "broker.invalid:5672": 1}, far.dialled(),
			"each address is tried through it")

		b.forceClose(t, "tunnelled")

		b.connected(t, "tunnelled", first)
		reconnected(t, conn)
		assert.Equal(t, 2, far.dialled()["broker.invalid:5672"])
	})

	t.Run("named client, before the app starts", func(t *testing.T) {
		t.Parallel()

		b.addUser(t, "early", "early-s3cret")

		far := &farSide{hosts: map[string]string{"broker.invalid:5672": b.addr}}

		var got conns

		app := fxtest.New(t,
			amqpclient.Module,
			amqpclient.ProvideClient("orders", func() amqpclient.Spec {
				return privately(b.spec("early", "early-s3cret"), "broker.invalid:5672")
			}),
			fx.Populate(&got),
			dialer.Module,
			dialer.ProvideBackend("far", func() func(string, struct{}) *farSide {
				return func(string, struct{}) *farSide { return far }
			}),
			dialer.ProvideConfig(func() dialer.Config[struct{}] { return dialer.Config[struct{}]{"private": {}} }),
		)

		b.connected(t, "early")
		assert.False(t, got.Orders.IsClosed(), "connected, though the app hasn't started")
		assert.Equal(t, map[string]int{"broker.invalid:5672": 1}, far.dialled())

		app.RequireStart()
		app.RequireStop()
	})
}
