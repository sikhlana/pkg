package httpbroadcast_test

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpbroadcast"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// runnersParams collects a test app's kernelrun runners.
type runnersParams struct {
	fx.In

	Runners []kernelrun.Runner `group:"kernelrun:runner"`
}

// app is a started test app, and its runners.
type app struct {
	sender   broadcast.Sender
	receiver *broadcast.Receiver
	runners  []kernelrun.Runner
}

// replicaConfig is broadcast's config and the http section for a replica.
func replicaConfig(mode string) (broadcast.Config, httpbroadcast.Config) {
	return broadcast.Config{Mode: mode}, httpbroadcast.Config{
		Publish:   publishTo("key"),
		Subscribe: subscribeOn("key"),
	}
}

// buildApp builds and starts an app listing httpserver.Module, whose servers built records, httpbroadcast.Module
// with the network's clients and res and fastRetries, and broadcast with its runner and a short heartbeat, and stops
// it when the test ends.
func buildApp(t *testing.T, mode string, built *capture, n *network, res *resolver, opts ...fx.Option) *app {
	t.Helper()

	a := &app{}
	bc, hc := replicaConfig(mode)
	fxApp := fxtest.New(t,
		fx.NopLogger,
		httpserver.Module,
		fx.Decorate(built.provider),
		fx.Supply(n.clients()),
		httpbroadcast.Module,
		httpbroadcast.WithResolver(res),
		httpbroadcast.WithSettings(fastRetries()),
		broadcast.Module,
		broadcast.WithSettings(broadcast.Settings{
			HeartbeatInterval: 20 * time.Millisecond,
			HeartbeatTimeout:  300 * time.Millisecond,
		}),
		broadcast.ProvideRunner(),
		fx.Supply(bc, hc),
		fx.Options(opts...),
		fx.Populate(&a.sender, &a.receiver),
		fx.Invoke(func(p runnersParams) { a.runners = p.Runners }),
	)

	fxApp.RequireStart()
	t.Cleanup(fxApp.RequireStop)

	return a
}

// run runs the app's runners until the test ends, and waits for its receiver to serve.
func (a *app) run(t *testing.T) {
	t.Helper()

	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))

	var wg sync.WaitGroup

	for _, r := range a.runners {
		wg.Go(func() { _ = r.Func(ctx) })
	}

	t.Cleanup(func() {
		cancel()
		wg.Wait()
	})

	check := a.receiver.Check()

	require.Eventually(t, func() bool { return check(t.Context()) == nil }, 5*time.Second, time.Millisecond)
}

// keys collects the strings a subscriber was called with.
type collected struct {
	mu  sync.Mutex
	got []string
}

// subscribe registers c as a subscriber of cache.evict.
func (c *collected) subscribe() fx.Option {
	return broadcast.ProvideSubscriber[string]("cache.evict", func() func(context.Context, string) error {
		return func(_ context.Context, v string) error {
			c.mu.Lock()
			defer c.mu.Unlock()

			c.got = append(c.got, v)

			return nil
		}
	})
}

// values returns what the subscriber was called with.
func (c *collected) values() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.got)
}

func TestTwoAppsExchangeBroadcastsAndHeartbeats(t *testing.T) {
	t.Parallel()

	var gotA, gotB collected

	n, res := newNetwork(), &resolver{}
	builtA, builtB := &capture{}, &capture{}
	a := buildApp(t, "http", builtA, n, res, gotA.subscribe())
	b := buildApp(t, "http", builtB, n, res, gotB.subscribe())

	n.route("10.0.0.1", builtA.addrs()[0])
	n.route("10.0.0.2", builtB.addrs()[0])
	res.set("10.0.0.1", "10.0.0.2")
	a.run(t)
	b.run(t)

	require.NoError(t, a.sender.Broadcast(t.Context(), "cache.evict", "from a"))
	require.Eventually(t, func() bool { return slices.Equal(gotB.values(), []string{"from a"}) }, 5*time.Second,
		time.Millisecond)
	require.Eventually(t, func() bool { return len(gotA.values()) > 0 }, 5*time.Second, time.Millisecond)

	// Heartbeats every 20ms keep both checks passing well past their 300ms timeout, and the sender's own echo,
	// posted to its own address, has long been dropped.
	time.Sleep(500 * time.Millisecond)
	assert.Equal(t, []string{"from a"}, gotA.values(), "the sender's own subscriber ran once")
	require.NoError(t, a.receiver.HeartbeatCheck()(t.Context()))
	require.NoError(t, b.receiver.HeartbeatCheck()(t.Context()))
}

func TestTwoAppsBroadcastOverTLS(t *testing.T) {
	t.Parallel()

	// One certificate for the shared name alone serves both halves of every replica, as one issued for a headless
	// service would: the publisher verifies each peer against publish.tls.server_name, whatever address it dialled,
	// and the subscriber authenticates the publisher's client certificate by peer_name, with no pre-shared key.
	const shared = "peers"

	ca := newAuthority(t)
	certPEM, keyPEM := ca.issueFor(t, nil, shared)

	_, hc := replicaConfig("http")
	hc.Publish.PreSharedKeys = nil
	hc.Publish.TLS = tlsconfig.ClientConfig{
		Enabled:    true,
		CA:         configvalue.Literal(ca.certPEM),
		ServerName: shared,
		Cert:       configvalue.Literal(certPEM),
		Key:        configvalue.Literal(keyPEM),
	}
	hc.Subscribe.PreSharedKeys = nil
	hc.Subscribe.PeerName = shared
	hc.Subscribe.TLS = tlsconfig.ServerConfig{
		Enabled:    true,
		Cert:       configvalue.Literal(certPEM),
		Key:        configvalue.Literal(keyPEM),
		ClientCA:   configvalue.Literal(ca.certPEM),
		ClientAuth: tlsconfig.ClientAuthRequireAndVerify,
	}

	var gotA, gotB collected

	n, res := newNetwork(), &resolver{}
	overTLS := fx.Options(fx.Replace(hc), fx.Replace(n.realClients()))
	builtA, builtB := &capture{}, &capture{}
	a := buildApp(t, "http", builtA, n, res, gotA.subscribe(), overTLS)
	b := buildApp(t, "http", builtB, n, res, gotB.subscribe(), overTLS)

	n.route("10.0.0.1", builtA.addrs()[0])
	n.route("10.0.0.2", builtB.addrs()[0])
	res.set("10.0.0.1", "10.0.0.2")
	a.run(t)
	b.run(t)

	require.NoError(t, a.sender.Broadcast(t.Context(), "cache.evict", "from a"))
	require.Eventually(t, func() bool { return slices.Equal(gotB.values(), []string{"from a"}) }, 5*time.Second,
		time.Millisecond)

	// Heartbeats every 20ms, over the same TLS, keep both checks passing well past their 300ms timeout.
	time.Sleep(500 * time.Millisecond)
	require.NoError(t, a.receiver.HeartbeatCheck()(t.Context()))
	require.NoError(t, b.receiver.HeartbeatCheck()(t.Context()))
}

func TestUnselectedBackendBindsNothing(t *testing.T) {
	t.Parallel()

	var (
		got     collected
		clients atomic.Int32
	)

	built := &capture{}
	a := buildApp(t, "local", built, newNetwork(), &resolver{}, broadcast.ProvideLocal(), got.subscribe(),
		fx.Decorate(func(p httpclient.Provider) httpclient.Provider {
			return func(spec httpclient.Spec, opts ...httpclient.Option) (*http.Client, error) {
				clients.Add(1)

				return p(spec, opts...)
			}
		}),
	)

	a.run(t)

	require.NoError(t, a.sender.Broadcast(t.Context(), "cache.evict", "k"))
	assert.Empty(t, built.addrs(), "no server was built")
	assert.Zero(t, clients.Load(), "no client was built")
}

func TestOnlyBackendCarriesBroadcastsWithoutAMode(t *testing.T) {
	t.Parallel()

	var gotA, gotB collected

	n, res := newNetwork(), &resolver{}
	builtA, builtB := &capture{}, &capture{}
	a := buildApp(t, "", builtA, n, res, gotA.subscribe())
	b := buildApp(t, "", builtB, n, res, gotB.subscribe())

	n.route("10.0.0.1", builtA.addrs()[0])
	n.route("10.0.0.2", builtB.addrs()[0])
	res.set("10.0.0.1", "10.0.0.2")
	a.run(t)
	b.run(t)

	require.NoError(t, a.sender.Broadcast(t.Context(), "cache.evict", "over http"))
	require.Eventually(t, func() bool { return slices.Equal(gotB.values(), []string{"over http"}) }, 5*time.Second,
		time.Millisecond)
}

func TestClientAndServerRunAtTheirModulesDefaults(t *testing.T) {
	t.Parallel()

	var (
		mu      sync.Mutex
		clients []httpclient.Spec
	)

	n, res := newNetwork(), &resolver{}
	built := &capture{}
	a := buildApp(t, "http", built, n, res, (&collected{}).subscribe(),
		fx.Decorate(func(p httpclient.Provider) httpclient.Provider {
			return func(spec httpclient.Spec, opts ...httpclient.Option) (*http.Client, error) {
				mu.Lock()

				clients = append(clients, spec)
				mu.Unlock()

				return p(spec, opts...)
			}
		}),
	)

	n.route("10.0.0.1", built.addrs()[0])
	res.set("10.0.0.1")
	a.run(t)

	require.NoError(t, a.sender.Broadcast(t.Context(), "cache.evict", "k"))

	built.mu.Lock()
	specs := slices.Clone(built.specs)
	built.mu.Unlock()

	require.Len(t, specs, 1)
	assert.Equal(t, httpserver.Settings{}, specs[0].Settings, "the server runs at httpserver's defaults")

	mu.Lock()
	defer mu.Unlock()

	require.Len(t, clients, 1)
	assert.Equal(t, httpclient.Settings{}, clients[0].Settings, "the client runs at httpclient's defaults")
}
