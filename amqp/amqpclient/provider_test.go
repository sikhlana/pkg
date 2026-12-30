package amqpclient_test

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net"
	"os"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// parse parses each URL as amqp091 does when it dials.
func parse(t *testing.T, urls []string) []amqp.URI {
	t.Helper()

	uris := make([]amqp.URI, 0, len(urls))

	for _, u := range urls {
		uri, err := amqp.ParseURI(u)
		require.NoError(t, err)

		uris = append(uris, uri)
	}

	return uris
}

func TestResolverBuildsOneURLPerAddressInOrder(t *testing.T) {
	t.Parallel()

	cfg := amqpclient.Config{
		Addrs:    []string{"broker-a.internal:5672", "[fd00::10]:5673"},
		User:     "orders",
		Password: configvalue.Literal("p@ss:w/rd #1?"),
		Vhost:    "orders/prod",
	}

	r, _, err := amqpclient.ConnectionSettings(amqpclient.Spec{Config: cfg})
	require.NoError(t, err)

	urls, err := r.Resolve()
	require.NoError(t, err)

	uris := parse(t, urls)
	require.Len(t, uris, 2)

	assert.Equal(t, "amqp", uris[0].Scheme)
	assert.Equal(t, "broker-a.internal", uris[0].Host)
	assert.Equal(t, 5672, uris[0].Port)
	assert.Equal(t, "fd00::10", uris[1].Host)
	assert.Equal(t, 5673, uris[1].Port)

	for _, uri := range uris {
		assert.Equal(t, "orders", uri.Username)
		assert.Equal(t, "p@ss:w/rd #1?", uri.Password)
		assert.Equal(t, "/", uri.Vhost, "the vhost travels in the config, not the URL")
	}
}

func TestResolverWithoutPasswordCarriesTheUserOnly(t *testing.T) {
	t.Parallel()

	r, _, err := amqpclient.ConnectionSettings(
		amqpclient.Spec{Config: amqpclient.Config{Addrs: []string{"broker.internal:5672"}, User: "orders"}},
	)
	require.NoError(t, err)

	urls, err := r.Resolve()
	require.NoError(t, err)
	assert.Equal(t, []string{"amqp://orders@broker.internal:5672"}, urls)
}

func TestResolverRereadsARotatedPassword(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := writeFile(t, dir, "password", "first")

	cfg := amqpclient.Config{Addrs: []string{"broker.internal:5672"}, User: "orders", Password: fileURI[string](path)}

	r, _, err := amqpclient.ConnectionSettings(
		amqpclient.Spec{Config: cfg, ReloadInterval: time.Millisecond},
	)
	require.NoError(t, err)

	urls, err := r.Resolve()
	require.NoError(t, err)
	assert.Equal(t, "first", parse(t, urls)[0].Password)

	writeFile(t, dir, "password", "second")

	require.Eventually(t, func() bool {
		urls, err = r.Resolve()

		return err == nil && parse(t, urls)[0].Password == "second"
	}, 5*time.Second, 5*time.Millisecond)
}

func TestConnectionSettingsMapTheSpec(t *testing.T) {
	t.Parallel()

	spec := amqpclient.Spec{
		Config:    amqpclient.Config{Addrs: []string{"broker.internal:5672"}, User: "orders"},
		Heartbeat: 3 * time.Second,
	}

	_, named, err := amqpclient.ConnectionSettings(spec, amqpclient.WithName("orders"))
	require.NoError(t, err)

	assert.Equal(t, "orders", named.Properties["connection_name"])
	assert.Equal(t, amqp.NewConnectionProperties()["product"], named.Properties["product"],
		"the default properties stay")
	assert.Equal(t, 3*time.Second, named.Heartbeat)
	assert.Nil(t, named.Recovery, "amqp091's own recovery would race go-rabbitmq's")
	assert.Nil(t, named.TLSClientConfig, "TLS happens in the dial")
	assert.NotNil(t, named.Dial)

	_, unnamed, err := amqpclient.ConnectionSettings(spec, nil)
	require.NoError(t, err)
	assert.NotContains(t, unnamed.Properties, "connection_name")
}

func TestConnectionSettingsRejectANegativeReloadInterval(t *testing.T) {
	t.Parallel()

	spec := amqpclient.Spec{
		Config: amqpclient.Config{
			Addrs:    []string{"broker.internal:5672"},
			User:     "orders",
			Password: configvalue.Literal("pw"),
		},
		ReloadInterval: -time.Second,
	}

	_, _, err := amqpclient.ConnectionSettings(spec)
	require.Error(t, err)
}

func TestDialVerifiesEachHostUnderItsOwnName(t *testing.T) {
	t.Parallel()

	ca := newAuthority(t)
	listeners := map[string]string{
		"broker-a.internal": ca.tlsListener(t, "broker-a.internal"),
		"broker-b.internal": ca.tlsListener(t, "broker-b.internal"),
	}

	tlsCfg, err := tlsconfig.ClientConfig{Enabled: true, CA: configvalue.Literal(ca.pem)}.TLSConfig(nil)
	require.NoError(t, err)

	route := func(swap bool) func(ctx context.Context, network, addr string) (net.Conn, error) {
		return func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, _ := net.SplitHostPort(addr)

			if swap {
				host = map[string]string{"broker-a.internal": "broker-b.internal", "broker-b.internal": "broker-a.internal"}[host]
			}

			var d net.Dialer

			return d.DialContext(ctx, network, listeners[host])
		}
	}

	dial := amqpclient.NewDialer(5*time.Second, tlsCfg, "", route(false))

	for _, addr := range []string{"broker-a.internal:5671", "broker-b.internal:5671", "broker-a.internal:5671"} {
		conn, dialErr := dial("tcp", addr)
		require.NoError(t, dialErr, addr)
		require.NoError(t, conn.Close())
	}

	swapped := amqpclient.NewDialer(5*time.Second, tlsCfg, "", route(true))

	_, err = swapped("tcp", "broker-a.internal:5671")
	require.Error(t, err, "broker-b's certificate doesn't carry broker-a's name")
	assert.Contains(t, err.Error(), "broker-a.internal:5671")
}

func TestBuildFailsWithinTheConnectTimeoutWhenTheBrokerStalls(t *testing.T) {
	t.Parallel()

	ca := newAuthority(t)

	tests := []struct {
		name string
		tls  tlsconfig.ClientConfig
	}{
		{"after TCP", tlsconfig.ClientConfig{}},
		{"after TCP, before TLS", tlsconfig.ClientConfig{Enabled: true, CA: configvalue.Literal(ca.pem)}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			spec := amqpclient.Spec{
				Config:         amqpclient.Config{Addrs: []string{silentListener(t)}, User: "orders", TLS: tt.tls},
				ConnectTimeout: 300 * time.Millisecond,
			}

			begun := time.Now()
			_, err := amqpclient.NewProvider(amqpclient.ProviderParams{})(spec)

			require.Error(t, err)
			assert.Less(t, time.Since(begun), 5*time.Second)
		})
	}
}

func TestBuildFailsWithinTheConnectTimeoutWhenTLSStalls(t *testing.T) {
	t.Parallel()

	ca := newAuthority(t)

	// The listener completes TLS, then never speaks AMQP.
	spec := amqpclient.Spec{
		Config: amqpclient.Config{
			Addrs: []string{ca.tlsListener(t, "localhost")},
			User:  "orders",
			TLS:   tlsconfig.ClientConfig{Enabled: true, CA: configvalue.Literal(ca.pem), ServerName: "localhost"},
		},
		ConnectTimeout: 300 * time.Millisecond,
	}

	begun := time.Now()
	_, err := amqpclient.NewProvider(amqpclient.ProviderParams{})(spec)

	require.Error(t, err)
	assert.Less(t, time.Since(begun), 5*time.Second)
}

func TestAWriteTheBrokerDoesntReadFails(t *testing.T) {
	t.Parallel()

	ca := newAuthority(t)
	certPEM, keyPEM := ca.leaf(t, []string{"localhost"}, nil)

	pair, pairErr := tls.X509KeyPair(certPEM, keyPEM)
	require.NoError(t, pairErr)

	for name, tt := range map[string]struct {
		server *tls.Config
		client tlsconfig.ClientConfig
	}{
		"plain": {},
		"tls": {
			server: &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12},
			client: tlsconfig.ClientConfig{Enabled: true, CA: configvalue.Literal(ca.pem), ServerName: "localhost"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Writes get one and a half heartbeats.
			const allowed = 1500 * time.Millisecond

			_, cfg, err := amqpclient.ConnectionSettings(amqpclient.Spec{
				Config:    amqpclient.Config{Addrs: []string{"localhost:5672"}, User: "orders", TLS: tt.client},
				Heartbeat: time.Second,
			})
			require.NoError(t, err)

			conn, err := cfg.Dial("tcp", deafListener(t, tt.server))
			require.NoError(t, err)

			t.Cleanup(func() { _ = conn.Close() })

			// As amqp091 does once the connection is open.
			require.NoError(t, conn.SetDeadline(time.Time{}))

			// Each write gets its own time, so a connection may sit idle for longer.
			time.Sleep(allowed + 100*time.Millisecond)

			_, err = conn.Write([]byte("small enough for the socket to hold"))
			require.NoError(t, err)

			began := time.Now()
			failed := make(chan error, 1)

			go func() {
				_, writeErr := conn.Write(make([]byte, 64<<20))

				failed <- writeErr
			}()

			select {
			case err = <-failed:
				require.ErrorIs(t, err, os.ErrDeadlineExceeded)
				assert.GreaterOrEqual(t, time.Since(began), allowed)
			case <-time.After(allowed + 3*time.Second):
				require.FailNow(t, "the write is still blocked")
			}
		})
	}
}

func TestBuildConnects(t *testing.T) {
	t.Parallel()

	conn := build(
		t,
		amqpclient.ProviderParams{},
		amqpclient.Spec{Config: amqpclient.Config{Addrs: []string{fakeBroker(t)}, User: "orders"}},
	)

	assert.False(t, conn.IsClosed())
	require.NoError(t, conn.Close())
	assert.True(t, conn.IsClosed())
}

func TestBuildTriesTheAddressesInTurn(t *testing.T) {
	t.Parallel()

	var logs syncBuffer

	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	down := refusingAddr(t)
	cfg := amqpclient.Config{
		Addrs:    []string{down, fakeBroker(t)},
		User:     "orders",
		Password: configvalue.Literal("hunter2"),
	}

	conn := build(
		t,
		amqpclient.ProviderParams{Logger: logger},
		amqpclient.Spec{Config: cfg},
		amqpclient.WithName("orders"),
	)

	assert.False(t, conn.IsClosed())
	assert.Contains(t, logs.String(), down, "the failed address is logged")
	assert.Contains(t, logs.String(), "client=orders")
	assert.NotContains(t, logs.String(), "hunter2")
}

func TestBuildFailureNamesTheAddressNotThePassword(t *testing.T) {
	t.Parallel()

	var logs syncBuffer

	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	addr := refusingAddr(t)
	cfg := amqpclient.Config{Addrs: []string{addr}, User: "orders", Password: configvalue.Literal("hunter2")}

	_, err := amqpclient.NewProvider(amqpclient.ProviderParams{Logger: logger})(amqpclient.Spec{Config: cfg})

	require.Error(t, err)
	assert.Contains(t, err.Error(), addr)
	assert.NotContains(t, err.Error(), "hunter2")
	assert.NotContains(t, logs.String(), "hunter2")
}

func TestBuildValidatesTheConfig(t *testing.T) {
	t.Parallel()

	_, err := amqpclient.NewProvider(
		amqpclient.ProviderParams{},
	)(
		amqpclient.Spec{Config: amqpclient.Config{User: "orders"}},
	)

	require.Error(t, err)
	assert.Equal(t, []string{"addrs"}, keys(t, err))
}

func TestBuildFailureForAnUnparsableAddressKeepsThePasswordOut(t *testing.T) {
	t.Parallel()

	var logs syncBuffer

	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	cfg := amqpclient.Config{
		Addrs:    []string{"[127.0.0.1]:5672"},
		User:     "orders",
		Password: configvalue.Literal("s3cret"),
	}

	_, err := amqpclient.NewProvider(amqpclient.ProviderParams{Logger: logger})(amqpclient.Spec{Config: cfg})

	require.ErrorIs(t, err, amqpclient.ErrInvalidAddress)
	assert.NotContains(t, err.Error(), "s3cret")
	assert.NotContains(t, logs.String(), "s3cret")
}
