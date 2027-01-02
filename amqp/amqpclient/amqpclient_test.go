package amqpclient_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcrabbitmq "github.com/testcontainers/testcontainers-go/modules/rabbitmq"
	"github.com/wagslane/go-rabbitmq"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// image is the RabbitMQ image the integration tests run, with the management plugin they inspect connections through.
const image = "rabbitmq:4.1-management-alpine"

// Admin credentials for the management API. The connections under test use users of their own.
const (
	adminUser     = "admin"
	adminPassword = "admin-s3cret"
)

// eventually is how long a test waits for the broker or a connection to catch up.
const eventually = 60 * time.Second

// broker is a RabbitMQ container, its AMQP address and its management API.
type broker struct {
	ctr  *tcrabbitmq.RabbitMQContainer
	addr string
	api  string
}

// connection is the part of a management API connection the tests read.
type connection struct {
	Name             string `json:"name"`
	User             string `json:"user"`
	Vhost            string `json:"vhost"`
	Timeout          int    `json:"timeout"`
	ClientProperties struct {
		ConnectionName string `json:"connection_name"`
	} `json:"client_properties"`
}

// startBroker starts a RabbitMQ container with opts, skipping under -short, and terminates it at the end of the test.
// port is the AMQP port the tests connect to: 5672, or 5671 for TLS.
func startBroker(t *testing.T, port string, opts ...testcontainers.ContainerCustomizer) broker {
	t.Helper()

	if testing.Short() {
		t.Skip("starts a RabbitMQ container")
	}

	opts = append(opts, tcrabbitmq.WithAdminUsername(adminUser), tcrabbitmq.WithAdminPassword(adminPassword))

	ctr, err := tcrabbitmq.Run(t.Context(), image, opts...)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	host, err := ctr.Host(t.Context())
	require.NoError(t, err)

	mapped, err := ctr.MappedPort(t.Context(), port)
	require.NoError(t, err)

	api, err := ctr.HttpURL(t.Context())
	require.NoError(t, err)

	return broker{ctr: ctr, addr: net.JoinHostPort(host, strconv.Itoa(int(mapped.Num()))), api: api}
}

// execAttempt bounds one run of a command in a container. Rarely a run never ends, which without a bound holds the test
// until the whole suite times out.
const execAttempt = 30 * time.Second

// rabbitmqctl runs rabbitmqctl with args in the container, failing the test on a non-zero exit or a run that outlasts
// execAttempt, naming the command either way.
func (b broker) rabbitmqctl(t *testing.T, args ...string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), execAttempt)
	defer cancel()

	code, out, err := b.ctr.Exec(ctx, append([]string{"rabbitmqctl"}, args...))
	require.NoError(t, err, "running rabbitmqctl %v", args)

	text, err := io.ReadAll(out)
	require.NoError(t, err, "reading rabbitmqctl %v", args)
	require.Zero(t, code, "rabbitmqctl %v: %s", args, text)
}

// addUser adds a user with password and every permission on the default virtual host.
func (b broker) addUser(t *testing.T, user, password string) {
	t.Helper()

	b.rabbitmqctl(t, "add_user", user, password)
	b.rabbitmqctl(t, "set_permissions", "-p", "/", user, ".*", ".*", ".*")
}

// spec returns a Spec for the broker's address, as user with password, reconnecting quickly.
func (b broker) spec(user, password string) amqpclient.Spec {
	return amqpclient.Spec{
		Config: amqpclient.Config{
			Addrs:    []string{b.addr},
			User:     user,
			Password: configvalue.Literal(password),
		},
		ReconnectInterval: 200 * time.Millisecond,
	}
}

// request sends a management API request and returns the response body, failing t on an unexpected status. t is a
// require.TestingT, so a poll can pass its *assert.CollectT and report the real error once the poll times out.
func (b broker) request(ctx context.Context, t require.TestingT, method, path string, want int) []byte {
	req, err := http.NewRequestWithContext(ctx, method, b.api+path, nil)
	require.NoError(t, err)
	req.SetBasicAuth(adminUser, adminPassword)

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, want, resp.StatusCode, string(body))

	return body
}

// connections returns the broker's connections authenticated as user, failing t when the management API does.
func (b broker) connections(ctx context.Context, t require.TestingT, user string) []connection {
	var all, got []connection

	require.NoError(t, json.Unmarshal(b.request(ctx, t, http.MethodGet, "/api/connections", http.StatusOK), &all))

	for _, c := range all {
		if c.User == user {
			got = append(got, c)
		}
	}

	return got
}

// connected waits until user has exactly one connection whose name isn't in old, and returns it.
func (b broker) connected(t *testing.T, user string, old ...connection) connection {
	t.Helper()

	var got connection

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		conns := b.connections(t.Context(), c, user)

		require.Len(c, conns, 1, "user %s connects", user)

		for _, o := range old {
			require.NotEqual(c, o.Name, conns[0].Name, "user %s connects again", user)
		}

		got = conns[0]
	}, eventually, 100*time.Millisecond)

	return got
}

// forceClose closes every connection of user through the management API.
func (b broker) forceClose(t *testing.T, user string) {
	t.Helper()

	for _, c := range b.connections(t.Context(), t, user) {
		b.request(t.Context(), t, http.MethodDelete, "/api/connections/"+url.PathEscape(c.Name), http.StatusNoContent)
	}
}

// assertNoConnection asserts that user has no connection now, nor a while after.
func (b broker) assertNoConnection(t *testing.T, user string) {
	t.Helper()

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Empty(c, b.connections(t.Context(), c, user))
	}, eventually, 100*time.Millisecond)

	time.Sleep(2 * time.Second) // ten reconnect intervals

	assert.Empty(t, b.connections(t.Context(), t, user), "nothing reconnects")
}

// reconnected waits until conn is open again.
func reconnected(t *testing.T, conn *rabbitmq.Conn) {
	t.Helper()

	require.Eventually(t, func() bool { return !conn.IsClosed() }, eventually, 50*time.Millisecond)
}

func TestRabbitMQ(t *testing.T) {
	t.Parallel()

	b := startBroker(t, tcrabbitmq.DefaultAMQPPort)

	// The subtests share the broker, each as a user of its own.

	t.Run("connects with the defaults", func(t *testing.T) {
		t.Parallel()

		b.addUser(t, "defaults", "defaults-s3cret")

		var logs syncBuffer

		p := amqpclient.ProviderParams{
			Logger: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		}

		conn := build(t, p, amqpclient.Spec{Config: amqpclient.Config{
			Addrs:    []string{b.addr},
			User:     "defaults",
			Password: configvalue.Literal("defaults-s3cret"),
		}})

		c := b.connected(t, "defaults")

		assert.False(t, conn.IsClosed())
		assert.Equal(t, "/", c.Vhost)
		assert.Equal(t, 10, c.Timeout, "the heartbeat")

		b.forceClose(t, "defaults")
		b.connected(t, "defaults", c)

		// go-rabbitmq says how long it's about to wait, which a busy machine doesn't change.
		waits := regexp.MustCompile(`waiting (\S+) to attempt to reconnect`).FindStringSubmatch(logs.String())
		require.Len(t, waits, 2, "the wait before the first attempt:\n%s", logs.String())

		wait, err := time.ParseDuration(waits[1])
		require.NoError(t, err)
		assert.LessOrEqual(t, wait, time.Second)
		assert.GreaterOrEqual(t, wait, 750*time.Millisecond, "a second, less up to a quarter of jitter")
	})

	t.Run("reconnects after a forced close", func(t *testing.T) {
		t.Parallel()

		b.addUser(t, "forced", "forced-s3cret")

		conn := build(t, amqpclient.ProviderParams{}, b.spec("forced", "forced-s3cret"))
		first := b.connected(t, "forced")

		b.forceClose(t, "forced")

		b.connected(t, "forced", first)
		reconnected(t, conn)
	})

	t.Run("picks up a rotated password", func(t *testing.T) {
		t.Parallel()

		b.addUser(t, "rotating", "first-s3cret")

		dir := t.TempDir()
		path := writeFile(t, dir, "password", "first-s3cret")
		spec := b.spec("rotating", "")
		spec.Config.Password = fileURI[string](path)
		spec.ReloadInterval = 10 * time.Millisecond

		conn := build(t, amqpclient.ProviderParams{}, spec)
		first := b.connected(t, "rotating")

		b.rabbitmqctl(t, "change_password", "rotating", "second-s3cret")
		writeFile(t, dir, "password", "second-s3cret")
		time.Sleep(50 * time.Millisecond) // past the reload interval
		b.forceClose(t, "rotating")

		b.connected(t, "rotating", first)
		reconnected(t, conn)
	})

	t.Run("keeps the password out of errors and records", func(t *testing.T) {
		t.Parallel()

		b.addUser(t, "rejected", "right-s3cret")

		var logs syncBuffer

		p := amqpclient.ProviderParams{
			Logger: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		}

		_, err := amqpclient.NewProvider(p)(b.spec("rejected", "wrong-s3cret"), amqpclient.WithName("rejected"))
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "wrong-s3cret")
		assert.Contains(t, err.Error(), "username or password not allowed")

		build(t, p, b.spec("rejected", "right-s3cret"), amqpclient.WithName("rejected"))
		b.connected(t, "rejected")

		b.rabbitmqctl(t, "change_password", "rejected", "changed-s3cret")
		b.forceClose(t, "rejected")

		require.Eventually(t, func() bool {
			return countMatches(logs.String(), "level=ERROR", "error reconnecting", "client=rejected") > 0
		}, eventually, 50*time.Millisecond, "a failed reconnect is logged, naming the client")

		for _, secret := range []string{"wrong-s3cret", "right-s3cret", "changed-s3cret"} {
			assert.NotContains(t, logs.String(), secret)
		}
	})

	t.Run("tries the addresses in turn", func(t *testing.T) {
		t.Parallel()

		b.addUser(t, "several", "several-s3cret")

		down := refusingAddr(t)
		spec := b.spec("several", "several-s3cret")
		spec.Config.Addrs = []string{down, b.addr}

		conn := build(t, amqpclient.ProviderParams{}, spec)
		first := b.connected(t, "several")

		b.forceClose(t, "several")

		b.connected(t, "several", first)
		reconnected(t, conn)
	})

	t.Run("named in the broker and closed on stop", func(t *testing.T) {
		t.Parallel()

		b.addUser(t, "named", "named-s3cret")

		var got conns

		app := fxtest.New(t,
			amqpclient.Module,
			amqpclient.ProvideClient("orders", func() amqpclient.Spec { return b.spec("named", "named-s3cret") }),
			fx.Populate(&got),
		)

		app.RequireStart()
		assert.Equal(t, "orders", b.connected(t, "named").ClientProperties.ConnectionName)

		app.RequireStop()
		assert.True(t, got.Orders.IsClosed())
		b.assertNoConnection(t, "named")
	})
}

// TestRabbitMQBrokerRestart has a broker of its own, since it stops and starts it.
func TestRabbitMQBrokerRestart(t *testing.T) {
	t.Parallel()

	b := startBroker(t, tcrabbitmq.DefaultAMQPPort)

	b.addUser(t, "restart", "restart-s3cret")

	conn := build(t, amqpclient.ProviderParams{}, b.spec("restart", "restart-s3cret"))
	first := b.connected(t, "restart")

	b.rabbitmqctl(t, "stop_app")
	require.Eventually(t, conn.IsClosed, eventually, 50*time.Millisecond)
	b.rabbitmqctl(t, "start_app")

	b.connected(t, "restart", first)
	reconnected(t, conn)
}

// TestRabbitMQStopDuringOutage has a broker of its own, since it stops and starts it.
func TestRabbitMQStopDuringOutage(t *testing.T) {
	t.Parallel()

	b := startBroker(t, tcrabbitmq.DefaultAMQPPort)

	b.addUser(t, "outage", "outage-s3cret")

	var got conns

	app := fx.New(
		fx.NopLogger,
		amqpclient.Module,
		amqpclient.ProvideClient("orders", func() amqpclient.Spec { return b.spec("outage", "outage-s3cret") }),
		fx.Populate(&got),
	)
	require.NoError(t, app.Start(t.Context()))
	b.connected(t, "outage")

	b.rabbitmqctl(t, "stop_app")
	require.Eventually(t, got.Orders.IsClosed, eventually, 50*time.Millisecond)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	require.NoError(t, app.Stop(ctx))

	b.rabbitmqctl(t, "start_app")
	b.assertNoConnection(t, "outage")
}

func TestRabbitMQTLS(t *testing.T) {
	t.Parallel()

	caPath, certPath, keyPath := newAuthority(t).issue(t, t.TempDir())

	b := startBroker(t, tcrabbitmq.DefaultAMQPSPort, tcrabbitmq.WithSSL(tcrabbitmq.SSLSettings{
		CACertFile:       caPath,
		CertFile:         certPath,
		KeyFile:          keyPath,
		VerificationMode: tcrabbitmq.SSLVerificationModeNone,
	}))

	b.addUser(t, "secure", "secure-s3cret")

	spec := b.spec("secure", "secure-s3cret")
	spec.Config.TLS = tlsconfig.ClientConfig{Enabled: true, CA: fileURI[[]byte](caPath)}

	conn := build(t, amqpclient.ProviderParams{}, spec)
	assert.False(t, conn.IsClosed())
	require.NoError(t, conn.Close())

	_, port, err := net.SplitHostPort(b.addr)
	require.NoError(t, err)

	spec.Config.Addrs = []string{net.JoinHostPort("127.0.0.1", port)}

	conn = build(t, amqpclient.ProviderParams{}, spec)
	assert.False(t, conn.IsClosed(), "the certificate carries the IP address, so the host verifies it")

	spec.Config.TLS.CA = configvalue.Literal(newAuthority(t).pem)

	_, err = amqpclient.NewProvider(amqpclient.ProviderParams{})(spec)
	require.Error(t, err, "a certificate from another CA fails")
}

// countMatches returns how many lines of text contain every one of subs.
func countMatches(text string, subs ...string) int {
	n := 0

	for line := range strings.SplitSeq(text, "\n") {
		all := true

		for _, s := range subs {
			if !strings.Contains(line, s) {
				all = false
			}
		}

		if all {
			n++
		}
	}

	return n
}
