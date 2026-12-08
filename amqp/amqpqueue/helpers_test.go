package amqpqueue_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcrabbitmq "github.com/testcontainers/testcontainers-go/modules/rabbitmq"
	"github.com/wagslane/go-rabbitmq"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/amqp/amqpqueue"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/queue"
)

// image is the RabbitMQ image the integration tests run: 4.3, the first with the per-consumer timeout argument.
const image = "rabbitmq:4.3-management-alpine"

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

// startBroker starts a RabbitMQ container, skipping under -short, and terminates it at the end of the test. With many
// containers starting at once, Docker can lose one's port mapping, or the container itself, after reporting it ready,
// so a container whose AMQP port doesn't show within a few seconds is replaced, up to startAttempts times.
func startBroker(t *testing.T) broker {
	t.Helper()

	if testing.Short() {
		t.Skip("starts a RabbitMQ container")
	}

	for attempt := 1; ; attempt++ {
		ctr, err := tcrabbitmq.Run(t.Context(), image,
			tcrabbitmq.WithAdminUsername(user),
			tcrabbitmq.WithAdminPassword(password),
		)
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
	}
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

// rabbitmqctl runs rabbitmqctl with args in the container, failing the test on a non-zero exit.
func (b broker) rabbitmqctl(t *testing.T, args ...string) {
	t.Helper()

	code, out, err := b.ctr.Exec(t.Context(), append([]string{"rabbitmqctl"}, args...))
	require.NoError(t, err)

	text, err := io.ReadAll(out)
	require.NoError(t, err)
	require.Zero(t, code, string(text))
}

// dropConnections closes every client connection, as a network failure would.
func (b broker) dropConnections(t *testing.T) {
	t.Helper()

	b.rabbitmqctl(t, "close_all_connections", "test drops the connection")
}

// client returns the amqpclient config for the broker, reconnecting quickly.
func (b broker) client() amqpclient.Config {
	return amqpclient.Config{
		Addrs:             []string{b.addr},
		User:              user,
		Password:          configvalue.Literal(password),
		ReconnectInterval: 200 * time.Millisecond,
	}
}

// config returns the connector's section for the broker, with tiers when any are given.
func (b broker) config(tiers ...time.Duration) amqpqueue.Config {
	return amqpqueue.Config{Client: b.client(), RetryTiers: tiers}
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

	require.Eventually(t, func() bool {
		d, ok, err := ch.Get(name, true)
		require.NoError(t, err)

		got = d

		return ok
	}, eventually, 10*time.Millisecond)

	return got
}

// depth returns how many messages name holds.
func depth(t *testing.T, ch *amqp.Channel, name string) int {
	t.Helper()

	q, err := ch.QueueDeclarePassive(name, true, false, false, false, nil)
	require.NoError(t, err)

	return q.Messages
}

// halves are a connector's open send half and a receiving half, closed when the test ends.
type halves struct {
	conn   *amqpqueue.Connector
	sender queue.SendCloser
	recv   queue.Receiver
}

// openHalves builds a connector for cfg and opens its send half and a receiving half for orders with opts.
func openHalves(
	t *testing.T,
	cfg amqpqueue.Config,
	opts queue.ReceiveOptions,
	logger *slog.Logger,
) halves {
	t.Helper()

	h := halves{conn: amqpqueue.New(amqpqueue.Params{
		Config:   cfg,
		Provider: amqpclient.NewProvider(amqpclient.ProviderParams{}),
		Logger:   logger,
	})}

	var err error

	h.sender, err = h.conn.OpenSender(t.Context())
	require.NoError(t, err)

	t.Cleanup(func() { _ = h.sender.Close(context.WithoutCancel(t.Context())) })

	if opts.Concurrency == 0 {
		opts.Concurrency = 1
	}

	if opts.HandlerTimeout == 0 {
		opts.HandlerTimeout = time.Minute
	}

	h.recv, err = h.conn.OpenReceiver(t.Context(), "orders", opts)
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

	ctx, cancel := context.WithTimeout(t.Context(), eventually)
	defer cancel()

	d, err := h.recv.Receive(ctx)
	require.NoError(t, err)

	return d
}

// counting returns an amqpclient.Provider that counts the connections it builds.
func counting(builds *atomic.Int32) amqpclient.Provider {
	next := amqpclient.NewProvider(amqpclient.ProviderParams{})

	return func(cfg amqpclient.Config, opts ...amqpclient.Option) (*rabbitmq.Conn, error) {
		builds.Add(1)

		return next(cfg, opts...)
	}
}

// runnersParams collects a test app's kernelrun runners.
type runnersParams struct {
	fx.In

	Runners []kernelrun.Runner `group:"kernelrun:runner"`
}

// service starts an app with queue in mode, its runner, amqpqueue with cfg and opts, runs it, waits for its worker to
// serve, and stops it all when the test ends. It returns the app's Sender.
func service(t *testing.T, mode string, cfg amqpqueue.Config, opts ...fx.Option) queue.Sender {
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
		fx.Supply(queue.Config{Mode: mode, MaxAttempts: 3, RetryDelay: time.Second}, cfg),
		amqpclient.Module,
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
