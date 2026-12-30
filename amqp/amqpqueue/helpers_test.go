package amqpqueue_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	tcrabbitmq "github.com/testcontainers/testcontainers-go/modules/rabbitmq"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/wagslane/go-rabbitmq"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/amqp/amqpqueue"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/queue"
)

// image is the RabbitMQ image the integration tests run: 4.3, the first with the per-consumer timeout argument.
const image = "rabbitmq:4.3-management-alpine"

// legacyImage is a RabbitMQ before 4.3, which ignores the per-consumer timeout argument.
const legacyImage = "rabbitmq:4.1-management-alpine"

// Credentials the tests connect with.
const (
	user     = "queue"
	password = "queue-s3cret"
)

// eventually is how long a test waits for the broker to catch up.
const eventually = 30 * time.Second

// broker is a RabbitMQ container and its AMQP address.
type broker struct {
	ctr  *tcrabbitmq.RabbitMQContainer
	addr string
}

// startAttempts is how many containers startBroker tries before failing the test.
const startAttempts = 3

// startBroker starts a RabbitMQ container from image, customised by opts (another image, a network and alias, a
// hostname, environment, files), skipping under -short, and terminates it at the end of the test. With many
// containers starting at once, Docker can lose one's port mapping, or the container itself, after reporting it ready,
// so a container whose AMQP port doesn't show within a few seconds is terminated and replaced, up to startAttempts
// times; terminating it first keeps a replaced container from answering for its network alias.
func startBroker(t *testing.T, opts ...testcontainers.ContainerCustomizer) broker {
	t.Helper()

	if testing.Short() {
		t.Skip("starts a RabbitMQ container")
	}

	opts = append([]testcontainers.ContainerCustomizer{
		tcrabbitmq.WithAdminUsername(user),
		tcrabbitmq.WithAdminPassword(password),
	}, opts...)

	for attempt := 1; ; attempt++ {
		ctr, err := tcrabbitmq.Run(t.Context(), image, opts...)
		testcontainers.CleanupContainer(t, ctr)

		if err == nil {
			if b, ok := reachable(t, ctr); ok {
				return b
			}

			err = errors.New("amqp port not mapped")
		}

		if attempt == startAttempts {
			require.NoError(t, err, "starting a broker after %d attempts", attempt)
		}

		t.Logf("starting a broker, attempt %d: %v", attempt, err)

		_ = testcontainers.TerminateContainer(ctr)
	}
}

// legacyConsumerTimeout is the node-wide consumer timeout startLegacyBroker sets.
const legacyConsumerTimeout = 5 * time.Second

// startLegacyBroker starts a RabbitMQ 4.1, skipping under -short, with a node-wide consumer timeout of
// legacyConsumerTimeout set by a conf.d drop-in beside the testcontainers module's own config file, which keeps the
// test user. Before 4.3 the broker checks the timeout on its channel tick, once a minute by default, so advanced.config
// lowers the tick to a second and the timeout fires within about a second of passing. The files are written to disk
// and copied by path, not from readers: testcontainers drains a reader when it copies it, so a container startBroker
// starts as a replacement would get empty files and the default timeout and tick.
func startLegacyBroker(t *testing.T) broker {
	t.Helper()

	dir := t.TempDir()
	dropIn := filepath.Join(dir, "90-consumer-timeout.conf")
	advanced := filepath.Join(dir, "advanced.config")

	require.NoError(t, os.WriteFile(dropIn,
		[]byte("consumer_timeout = "+strconv.Itoa(int(legacyConsumerTimeout.Milliseconds()))+"\n"), 0o600))
	require.NoError(t, os.WriteFile(advanced, []byte("[{rabbit, [{channel_tick_interval, 1000}]}].\n"), 0o600))

	return startBroker(t,
		testcontainers.WithImage(legacyImage),
		testcontainers.WithFiles(
			testcontainers.ContainerFile{
				HostFilePath:      dropIn,
				ContainerFilePath: "/etc/rabbitmq/conf.d/90-consumer-timeout.conf",
				FileMode:          0o644,
			},
			testcontainers.ContainerFile{
				HostFilePath:      advanced,
				ContainerFilePath: "/etc/rabbitmq/advanced.config",
				FileMode:          0o644,
			},
		),
	)
}

// clusterNodes is how many nodes startCluster starts.
const clusterNodes = 3

// cookie is the Erlang cookie the cluster's nodes share.
const cookie = "amqpqueue-test-cookie"

// startCluster starts a RabbitMQ cluster of clusterNodes nodes on its own Docker network, skipping under -short, and
// returns its nodes, node1 first. Each node's hostname is its network alias, so its node name is rabbit@<alias>, and
// the cookie reaches the server and rabbitmqctl as an Erlang argument, needing no cookie file. The other nodes join
// node1 and the cluster is returned once node1 reports every node running.
func startCluster(t *testing.T) []broker {
	t.Helper()

	if testing.Short() {
		t.Skip("starts a RabbitMQ cluster")
	}

	nw, err := network.New(t.Context())
	testcontainers.CleanupNetwork(t, nw)
	require.NoError(t, err)

	// A quorum queue keeps the messages a consumer on a lost node holds for consumer_disconnected_timeout, a minute by
	// default, before returning them; five seconds keeps a test that kills a node short.
	erlArgs := "-setcookie " + cookie
	serverArgs := erlArgs + " -rabbit consumer_disconnected_timeout 5000"
	nodes := make([]broker, clusterNodes)

	for i := range nodes {
		alias := "node" + strconv.Itoa(i+1)
		nodes[i] = startBroker(t,
			network.WithNetwork([]string{alias}, nw),
			testcontainers.WithConfigModifier(func(c *container.Config) { c.Hostname = alias }),
			testcontainers.WithEnv(map[string]string{
				"RABBITMQ_SERVER_ADDITIONAL_ERL_ARGS": serverArgs,
				"RABBITMQ_CTL_ERL_ARGS":               erlArgs,
			}),
		)
	}

	for _, n := range nodes[1:] {
		n.rabbitmqctl(t, "stop_app")
		n.rabbitmqctl(t, "join_cluster", "rabbit@node1")
		n.rabbitmqctl(t, "start_app")
	}

	// rabbitmqctl can fail while a node finishes starting, so a failing run is retried rather than failing the test.
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		var status struct {
			Running []string `json:"running_nodes"`
		}

		out, runErr := nodes[0].output(t.Context(), "rabbitmqctl", "cluster_status", "--formatter", "json")

		if !assert.NoError(c, runErr) || !assert.NoError(c, json.Unmarshal([]byte(out), &status), out) {
			return
		}

		assert.Len(c, status.Running, clusterNodes)
	}, eventually, 100*time.Millisecond, "every node joined and running")

	return nodes
}

// clusterConfig returns the backend's section for a cluster, listing its nodes' addresses in order, so the
// connection goes to the first while it's up.
func clusterConfig(nodes []broker) amqpqueue.Config {
	cfg := nodes[0].config()
	cfg.Client.Addrs = nil

	for _, n := range nodes {
		cfg.Client.Addrs = append(cfg.Client.Addrs, n.addr)
	}

	return cfg
}

// reachable returns ctr's AMQP address, waiting a few seconds for Docker to map its port, and false when it doesn't.
func reachable(t *testing.T, ctr *tcrabbitmq.RabbitMQContainer) (broker, bool) {
	t.Helper()

	host, err := ctr.Host(t.Context())
	if err != nil {
		return broker{}, false
	}

	deadline := time.Now().Add(10 * time.Second)

	for time.Now().Before(deadline) {
		if mapped, mapErr := ctr.MappedPort(t.Context(), "5672/tcp"); mapErr == nil {
			return broker{ctr: ctr, addr: net.JoinHostPort(host, strconv.Itoa(int(mapped.Num())))}, true
		}

		time.Sleep(100 * time.Millisecond)
	}

	return broker{}, false
}

// execAttempt bounds one run of a command in a container. Rarely, the exec's output stream never ends, whether the
// command stalls or Docker's attach never delivers its end, which without a bound holds the test until it times out.
const execAttempt = 30 * time.Second

// output runs cmd in the container and returns its output, stdout and stderr merged without Docker's stream headers,
// and an error on a non-zero exit or when the run outlasts execAttempt, naming cmd either way. It never fails the
// test, so a condition retried by require.EventuallyWithT can use it off the test's goroutine.
func (b broker) output(ctx context.Context, cmd ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, execAttempt)
	defer cancel()

	code, out, err := b.ctr.Exec(ctx, cmd, tcexec.Multiplexed())
	if err != nil {
		return "", fmt.Errorf("running %v: %w", cmd, err)
	}

	text, err := io.ReadAll(out)
	if err != nil {
		return "", fmt.Errorf("reading %v: %w", cmd, err)
	}

	if code != 0 {
		return string(text), fmt.Errorf("%v exited %d: %s", cmd, code, text)
	}

	return string(text), nil
}

// rabbitmqctl runs rabbitmqctl with args in the container once, failing the test on a non-zero exit or a run that
// outlasts execAttempt. It's for commands that mustn't run twice, such as join_cluster or add_user.
func (b broker) rabbitmqctl(t *testing.T, args ...string) {
	t.Helper()

	_, err := b.output(t.Context(), append([]string{"rabbitmqctl"}, args...)...)
	require.NoError(t, err)
}

// rabbitmqctlIdempotent runs an idempotent rabbitmqctl command, such as close_all_connections or set_policy, running
// it again on a fresh exec when the first run outlasts execAttempt, and fails the test when that fails too.
func (b broker) rabbitmqctlIdempotent(t *testing.T, args ...string) {
	t.Helper()

	cmd := append([]string{"rabbitmqctl"}, args...)

	_, err := b.output(t.Context(), cmd...)

	if errors.Is(err, context.DeadlineExceeded) && t.Context().Err() == nil {
		t.Logf("retrying after a stuck run: %v", err)

		_, err = b.output(t.Context(), cmd...)
	}

	require.NoError(t, err)
}

// leader returns the node leading the quorum queue name, as rabbitmq-queues reports it, or an error while it can't
// tell or no member reports itself leader yet. It never fails the test, for use in require.EventuallyWithT.
func (b broker) leader(ctx context.Context, name string) (string, error) {
	var members []struct {
		Node  string `json:"Node Name"`
		State string `json:"Raft State"`
	}

	out, err := b.output(ctx, "rabbitmq-queues", "quorum_status", name, "--formatter", "json")
	if err != nil {
		return "", err
	}

	if err = json.Unmarshal([]byte(out), &members); err != nil {
		return "", fmt.Errorf("reading quorum status %q: %w", out, err)
	}

	for _, m := range members {
		if m.State == "leader" {
			return m.Node, nil
		}
	}

	return "", errors.New("no member reports itself leader")
}

// dropConnections closes every client connection, as a network failure would.
func (b broker) dropConnections(t *testing.T) {
	t.Helper()

	b.rabbitmqctlIdempotent(t, "close_all_connections", "test drops the connection")
}

// client returns the amqpclient config for the broker.
func (b broker) client() amqpclient.Config {
	return amqpclient.Config{
		Addrs:    []string{b.addr},
		User:     user,
		Password: configvalue.Literal(password),
	}
}

// config returns the backend's section for the broker.
func (b broker) config() amqpqueue.Config {
	return amqpqueue.Config{Client: b.client()}
}

// link is a proxy to a broker whose connections a test can drop, as a failing network does, faster and more precisely
// timed than dropConnections.
type link struct {
	b broker
	l net.Listener

	// silent makes the link pass nothing on and leave new connections unanswered. dials counts the connections made while
	// the link is silent or down.
	silent atomic.Bool
	dials  atomic.Int32

	mu    sync.Mutex
	down  bool
	conns []net.Conn
}

// link returns a proxy to the broker, closed when the test ends.
func (b broker) link(t *testing.T) *link {
	t.Helper()

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	p := &link{b: b, l: l}

	go func() {
		for {
			client, acceptErr := l.Accept()
			if acceptErr != nil {
				return
			}

			p.forward(client)
		}
	}()

	t.Cleanup(func() {
		_ = l.Close()

		p.setDown(true)
	})

	return p
}

// config returns the backend's section for the broker through the link.
func (p *link) config() amqpqueue.Config {
	cfg := p.b.config()
	cfg.Client.Addrs = []string{p.l.Addr().String()}

	return cfg
}

// forward carries client's bytes to the broker and back, closes it while the link is down, or holds it unanswered while
// the link is silent.
func (p *link) forward(client net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.down {
		_ = client.Close()

		p.dials.Add(1)

		return
	}

	if p.silent.Load() {
		p.conns = append(p.conns, client)
		p.dials.Add(1)

		return
	}

	upstream, err := net.Dial("tcp", p.b.addr)
	if err != nil {
		_ = client.Close()

		return
	}

	p.conns = append(p.conns, client, upstream)

	go p.carry(upstream, client)
	go p.carry(client, upstream)
}

// carry copies src to dst until either closes, dropping what it reads while the link is silent.
func (p *link) carry(dst, src net.Conn) {
	defer func() { _ = dst.Close() }()

	for buf := make([]byte, 32<<10); ; {
		n, err := src.Read(buf)
		if err != nil {
			return
		}

		if p.silent.Load() {
			continue
		}

		if _, err = dst.Write(buf[:n]); err != nil {
			return
		}
	}
}

// cutOff silences the link, as a network partition does, dropping its connections first when drop is set, so the client
// dials again and gets no answer.
func (p *link) cutOff(drop bool) {
	p.silent.Store(true)

	if drop {
		p.setDown(true)
		p.setDown(false)
	}
}

// setDown drops every connection and refuses new ones, or accepts them again.
func (p *link) setDown(down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.down = down

	if down {
		for _, c := range p.conns {
			_ = c.Close()
		}

		p.conns = nil
	}
}

// flap drops the link's connections, waits for the broker to take back the one message a consumer behind the link
// holds from orders, then lets the consumer reconnect and fetch it again.
func (p *link) flap(t *testing.T) {
	t.Helper()

	ch := p.b.raw(t)

	p.setDown(true)
	waitDepth(t, ch, 1)
	p.setDown(false)
	waitDepth(t, ch, 0)

	// The broker has sent it, and nothing outside the client shows when it's been read.
	time.Sleep(200 * time.Millisecond)
}

// reconnectQuickly returns next with every connection it builds reconnecting after 200ms, rather than amqpclient's
// default 5s, so a test that drops connections doesn't wait the default out. The backend builds its connections at
// amqpclient's defaults, so tests change them only here.
func reconnectQuickly(next amqpclient.Provider) amqpclient.Provider {
	return func(spec amqpclient.Spec, opts ...amqpclient.Option) (*rabbitmq.Conn, error) {
		spec.ReconnectInterval = 200 * time.Millisecond

		return next(spec, opts...)
	}
}

// newBackend builds a backend over cfg and s, connecting through amqpclient's Provider as reconnectQuickly changes
// it, failing the test if New refuses them.
func newBackend(t *testing.T, cfg amqpqueue.Config, s amqpqueue.Settings, logger *slog.Logger) *amqpqueue.Backend {
	t.Helper()

	backend, err := amqpqueue.New(s, amqpqueue.Params{
		Config:   cfg,
		Provider: reconnectQuickly(amqpclient.NewProvider(amqpclient.ProviderParams{})),
		Logger:   logger,
	})
	require.NoError(t, err)

	return backend
}

// raw returns a plain amqp091 channel on the broker, closed when the test ends, for provisioning and inspecting
// queues as an operator's tooling would.
func (b broker) raw(t *testing.T) *amqp.Channel {
	t.Helper()

	conn, err := amqp.Dial(fmt.Sprintf("amqp://%s:%s@%s/", user, password, b.addr))
	require.NoError(t, err)

	t.Cleanup(func() { _ = conn.Close() })

	ch, err := conn.Channel()
	require.NoError(t, err)

	return ch
}

// queueArgs returns the arguments the README gives a handler's queue name.
func queueArgs(name string) amqp.Table {
	return amqp.Table{
		"x-queue-type":              "quorum",
		"x-dead-letter-exchange":    "",
		"x-dead-letter-routing-key": name + ".dlq",
		"x-dead-letter-strategy":    "at-least-once",
		"x-overflow":                "reject-publish",
		"x-delivery-limit":          int64(20),
	}
}

// retryArgs returns the arguments the README gives name's retry queue for tier.
func retryArgs(name string, tier time.Duration) amqp.Table {
	return amqp.Table{
		"x-queue-type":              "quorum",
		"x-message-ttl":             tier.Milliseconds(),
		"x-dead-letter-exchange":    "",
		"x-dead-letter-routing-key": name,
		"x-dead-letter-strategy":    "at-least-once",
		"x-overflow":                "reject-publish",
	}
}

// provision declares name, its dead-letter queue and one retry queue per tier (DefaultRetryTiers when none are given)
// with the README's arguments, as an operator would.
func (b broker) provision(t *testing.T, name string, tiers ...time.Duration) {
	t.Helper()

	if len(tiers) == 0 {
		tiers = amqpqueue.DefaultRetryTiers()
	}

	ch := b.raw(t)

	_, err := ch.QueueDeclare(name, true, false, false, false, queueArgs(name))
	require.NoError(t, err)

	_, err = ch.QueueDeclare(name+".dlq", true, false, false, false, amqp.Table{"x-queue-type": "quorum"})
	require.NoError(t, err)

	for _, tier := range tiers {
		retry := name + ".retry." + strconv.Itoa(int(tier/time.Second))

		_, err = ch.QueueDeclare(retry, true, false, false, false, retryArgs(name, tier))
		require.NoError(t, err)
	}
}

// get takes one message off name, waiting for it, and fails the test when none arrives.
func (b broker) get(t *testing.T, ch *amqp.Channel, name string) amqp.Delivery {
	t.Helper()

	var got amqp.Delivery

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		d, ok, err := ch.Get(name, true)

		if !assert.NoError(c, err) {
			return
		}

		got = d

		assert.True(c, ok, "a message on %s", name)
	}, eventually, 10*time.Millisecond)

	return got
}

// depth returns how many messages name holds ready.
func depth(t *testing.T, ch *amqp.Channel, name string) int {
	t.Helper()

	q, err := ch.QueueDeclarePassive(name, true, false, false, false, nil)
	require.NoError(t, err)

	return q.Messages
}

// waitDepth waits until orders holds want messages ready, failing the test with the last read's error or count when it
// never does, rather than failing it off the wait's goroutine. A failed read isn't recovered from: the broker closes
// ch on a failed passive declare, so the reads after it fail too.
func waitDepth(t *testing.T, ch *amqp.Channel, want int) {
	t.Helper()

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		q, err := ch.QueueDeclarePassive("orders", true, false, false, false, nil)

		if assert.NoError(c, err) {
			assert.Equal(c, want, q.Messages)
		}
	}, eventually, 10*time.Millisecond)
}

// halves are a backend's open send half and a receiving half, closed when the test ends.
type halves struct {
	backend *amqpqueue.Backend
	sender  queue.SendCloser
	recv    queue.Receiver
}

// openHalves builds a backend for cfg and opens its send half and a receiving half for orders with opts.
func openHalves(t *testing.T, cfg amqpqueue.Config, opts queue.ReceiveOptions) halves {
	t.Helper()

	return openHalvesWith(t, cfg, amqpqueue.Settings{}, opts, nil)
}

// openHalvesWith builds a backend for cfg and s and opens its send half and a receiving half for orders with opts.
func openHalvesWith(
	t *testing.T,
	cfg amqpqueue.Config,
	s amqpqueue.Settings,
	opts queue.ReceiveOptions,
	logger *slog.Logger,
) halves {
	t.Helper()

	h := halves{backend: newBackend(t, cfg, s, logger)}

	var err error

	h.sender, err = h.backend.OpenSender(t.Context())
	require.NoError(t, err)

	t.Cleanup(func() { _ = h.sender.Close(context.WithoutCancel(t.Context())) })

	if opts.Concurrency == 0 {
		opts.Concurrency = 1
	}

	if opts.HandlerTimeout == 0 {
		opts.HandlerTimeout = time.Minute
	}

	h.recv, err = h.backend.OpenReceiver(t.Context(), "orders", opts)
	require.NoError(t, err)

	t.Cleanup(func() { _ = h.recv.Close(context.WithoutCancel(t.Context())) })

	return h
}

// send sends a message with id to name through h's send half.
func (h halves) send(t *testing.T, name, id string) {
	t.Helper()

	require.NoError(t, h.sender.Send(t.Context(), name, queue.Message{
		ID:          id,
		ContentType: "application/json",
		Metadata:    map[string]string{"tenant": "acme"},
		Body:        []byte(`{"id":1}`),
	}))
}

// receive takes the next delivery from h's receiving half, failing the test when none comes.
func (h halves) receive(t *testing.T) queue.Delivery {
	t.Helper()

	return receiveFrom(t, h.recv)
}

// receiveFrom takes the next delivery from recv, failing the test when none comes.
func receiveFrom(t *testing.T, recv queue.Receiver) queue.Delivery {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), eventually)
	defer cancel()

	d, err := recv.Receive(ctx)
	require.NoError(t, err)

	return d
}

// counting returns an amqpclient.Provider that counts the connections it builds.
func counting(builds *atomic.Int32) amqpclient.Provider {
	next := amqpclient.NewProvider(amqpclient.ProviderParams{})

	return func(spec amqpclient.Spec, opts ...amqpclient.Option) (*rabbitmq.Conn, error) {
		builds.Add(1)

		return next(spec, opts...)
	}
}

// runnersParams collects a test app's kernelrun runners.
type runnersParams struct {
	fx.In

	Runners []kernelrun.Runner `group:"kernelrun:runner"`
}

// service starts an app with queue in amqp mode, its runner, amqpqueue with cfg and opts, runs it, waits for its worker
// to serve, and stops it all when the test ends. It returns the app's Sender.
func service(t *testing.T, cfg amqpqueue.Config, opts ...fx.Option) queue.Sender {
	t.Helper()

	var (
		sender  queue.Sender
		worker  *queue.Worker
		runners []kernelrun.Runner
	)

	app := fxtest.New(t,
		fx.NopLogger,
		queue.Module,
		queue.ProvideRunner(),
		queue.WithSettings(queue.Settings{MaxAttempts: 3, RetryDelay: time.Second}),
		fx.Supply(queue.Config{Mode: "amqp"}, cfg),
		amqpclient.Module,
		fx.Decorate(reconnectQuickly),
		amqpqueue.Module,
		fx.Options(opts...),
		fx.Populate(&sender, &worker),
		fx.Invoke(func(p runnersParams) { runners = p.Runners }),
	)

	app.RequireStart()

	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))

	var wg sync.WaitGroup

	for _, rn := range runners {
		wg.Go(func() { _ = rn.Func(ctx) })
	}

	t.Cleanup(func() {
		cancel()
		wg.Wait()
		app.RequireStop()
	})

	check := worker.Check()

	require.Eventually(t, func() bool { return check(t.Context()) == nil }, eventually, time.Millisecond)

	return sender
}

// recorder is a slog.Handler that keeps every record's message.
type recorder struct {
	mu       sync.Mutex
	messages []string
}

// Enabled reports true for every level.
func (*recorder) Enabled(context.Context, slog.Level) bool {
	return true
}

// Handle keeps rec's message.
func (r *recorder) Handle(_ context.Context, rec slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.messages = append(r.messages, rec.Message)

	return nil
}

// WithAttrs returns r.
func (r *recorder) WithAttrs([]slog.Attr) slog.Handler {
	return r
}

// WithGroup returns r.
func (r *recorder) WithGroup(string) slog.Handler {
	return r
}

// count returns how many records carry message.
func (r *recorder) count(message string) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	n := 0

	for _, m := range r.messages {
		if m == message {
			n++
		}
	}

	return n
}

// configKeys returns every key t's fields decode from, as configvalidator names them, beneath prefix.
func configKeys(t reflect.Type, prefix string) []string {
	var keys []string

	for f := range t.Fields() {
		segment, ok := configvalidator.KeySegment(f)

		if !ok {
			continue
		}

		key := prefix

		if segment != "" {
			key = strings.TrimPrefix(prefix+"."+segment, ".")
		}

		if f.Type.Kind() == reflect.Struct && !configvalidator.DecodesText(f.Type) {
			keys = append(keys, configKeys(f.Type, key)...)

			continue
		}

		keys = append(keys, key)
	}

	return keys
}
