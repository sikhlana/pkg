package amqpqueue_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wagslane/go-rabbitmq"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/amqp/amqpfaults"
	"go.saifmahmud.name/pkg/amqp/amqpqueue"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/queue"
)

func TestConfirmedSendCarriesEveryProperty(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	backend := newBackend(t, b.config(), amqpqueue.Settings{}, nil)

	sender, err := backend.OpenSender(t.Context())
	require.NoError(t, err)

	t.Cleanup(func() { _ = sender.Close(context.WithoutCancel(t.Context())) })

	before := time.Now().Add(-time.Second)

	require.NoError(t, sender.Send(t.Context(), "orders", queue.Message{
		ID:          "order-42",
		ContentType: "application/json; charset=utf-8",
		Metadata:    map[string]string{"traceparent": "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"},
		Body:        []byte(`{"id":42}`),
	}))

	got := b.get(t, b.raw(t), "orders")

	assert.Equal(t, "order-42", got.MessageId)
	assert.Equal(t, "application/json; charset=utf-8", got.ContentType)
	assert.Equal(t, amqp.Persistent, got.DeliveryMode)
	assert.Equal(t, "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01", got.Headers["traceparent"])
	assert.False(t, got.Timestamp.Before(before.Truncate(time.Second)))
	assert.JSONEq(t, `{"id":42}`, string(got.Body))
}

func TestSendToAMissingQueueIsDropped(t *testing.T) {
	t.Parallel()

	b := startBroker(t)

	backend := newBackend(t, b.config(), amqpqueue.Settings{}, nil)

	sender, err := backend.OpenSender(t.Context())
	require.NoError(t, err)

	t.Cleanup(func() { _ = sender.Close(context.WithoutCancel(t.Context())) })

	require.NoError(t, sender.Send(t.Context(), "invoices", queue.Message{ID: "m1", ContentType: "text/plain"}),
		"the broker confirms a message no queue takes, as the README warns")
}

func TestRetryableFailures(t *testing.T) {
	t.Parallel()

	for err, want := range map[error]bool{
		amqp.ErrClosed:                true,
		rabbitmq.ErrPublishBlocked:    true,
		rabbitmq.ErrPublishFlowPaused: true,
		amqpqueue.ErrNacked:           true,
		amqpqueue.ErrUnconfirmed:      true,
		context.Canceled:              false,
		amqpqueue.ErrSendNotOpen:      false,
		amqp.ErrCredentials:           false,
	} {
		assert.Equal(t, want, amqpqueue.Retryable(fmt.Errorf("publishing: %w", err)), "%v", err)
	}
}

func TestSendAfterCloseFailsAtOnce(t *testing.T) {
	t.Parallel()

	b := startBroker(t)

	backend := newBackend(t, b.config(), amqpqueue.Settings{}, nil)

	sender, err := backend.OpenSender(t.Context())
	require.NoError(t, err)
	require.NoError(t, sender.Close(t.Context()))

	err = sender.Send(context.WithoutCancel(t.Context()), "orders", queue.Message{ID: "m1"})

	require.ErrorIs(t, err, amqpqueue.ErrSendNotOpen)
}

func TestMissingConfirmationIsRetryable(t *testing.T) {
	t.Parallel()

	err := amqpqueue.Confirmed(t.Context(), []*amqp.DeferredConfirmation{nil})

	require.ErrorIs(t, err, amqpqueue.ErrUnconfirmed, "a channel not confirming yet gives no confirmation")
	assert.True(t, amqpqueue.Retryable(err))
}

func TestRefusedPublishFailsPromptlyWithItsCause(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")
	b.rabbitmqctl(t, "add_user", "reader", "reader-s3cret")
	b.rabbitmqctlIdempotent(t, "set_permissions", "-p", "/", "reader", "^$", "^$", "^orders$")

	cfg := b.config()
	cfg.Client.User = "reader"
	cfg.Client.Password = configvalue.Literal("reader-s3cret")

	backend := newBackend(t, cfg, amqpqueue.Settings{}, nil)

	sender, err := backend.OpenSender(t.Context())
	require.NoError(t, err)

	t.Cleanup(func() { _ = sender.Close(context.WithoutCancel(t.Context())) })

	ctx, cancel := context.WithTimeout(t.Context(), eventually)
	defer cancel()

	began := time.Now()
	err = sender.Send(ctx, "orders", queue.Message{ID: "m1", ContentType: "text/plain"})

	require.ErrorIs(t, err, faults.ErrAccessDenied, "the user may not write to the default exchange")
	assert.Less(t, time.Since(began), 10*time.Second, "failed at once rather than retrying until the context ended")
}

func TestARefusedMessageFailsAlone(t *testing.T) {
	t.Parallel()

	// beside is how many sends, and how many dead letters, are in flight beside the refused message.
	const beside = 4

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{Concurrency: beside})

	var held [beside]queue.Delivery

	for i := range held {
		h.send(t, "orders", strconv.Itoa(i))
		held[i] = h.receive(t)
	}

	ctx, cancel := context.WithTimeout(t.Context(), eventually)
	defer cancel()

	var (
		wg              sync.WaitGroup
		refused         error
		sent, dead      [beside]error
		writing, larger = make(chan struct{}), make([]byte, 16<<20+1) // One byte over RabbitMQ's default limit.
	)

	wg.Go(func() {
		close(writing)

		refused = h.sender.Send(ctx, "sink", queue.Message{ID: "refused", Body: larger})
	})

	<-writing
	time.Sleep(2 * time.Millisecond) // The rest wait for it to be written, and are on its channel when that closes.

	for i := range beside {
		wg.Go(func() { sent[i] = h.sender.Send(ctx, "sink", queue.Message{ID: "beside"}) })
		wg.Go(func() { dead[i] = held[i].DeadLetter(ctx, "requested") })
	}

	wg.Wait()

	require.ErrorIs(t, refused, amqpfaults.ErrPreconditionFailed)

	for i := range beside {
		require.NoError(t, sent[i], "a send beside the refused one")
		require.NoError(t, dead[i], "a dead letter beside the refused one")
	}

	assert.Equal(t, beside, depth(t, b.raw(t), "orders.dlq"))
	h.none(t, time.Second)
}

func TestSendResumesWhenTheBrokerRestartsWhileBlocking(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	backend := newBackend(t, b.config(), amqpqueue.Settings{}, nil)

	sender, err := backend.OpenSender(t.Context())
	require.NoError(t, err)

	t.Cleanup(func() { _ = sender.Close(context.WithoutCancel(t.Context())) })

	send := func(id string, within time.Duration) error {
		ctx, cancel := context.WithTimeout(t.Context(), within)
		defer cancel()

		return sender.Send(ctx, "orders", queue.Message{ID: id, ContentType: "text/plain"})
	}

	require.NoError(t, send("before", eventually))

	// A memory limit below what the broker already uses raises its alarm, which blocks the publishing connection.
	b.rabbitmqctl(t, "set_vm_memory_high_watermark", "absolute", "1MB")
	require.Eventually(t, func() bool {
		return errors.Is(send("during", 300*time.Millisecond), rabbitmq.ErrPublishBlocked)
	}, eventually, 10*time.Millisecond, "the broker blocks publishing")

	// A restart puts the limit back and drops the connection, so the broker never unblocks it.
	b.rabbitmqctl(t, "stop_app")
	b.rabbitmqctl(t, "start_app")

	require.NoError(t, send("after", eventually))
}

func TestCallsReturnAtTheirContextsWhileTheBrokerDoesntRead(t *testing.T) {
	t.Parallel()

	const (
		allowed = time.Second
		large   = 15 << 20 // Under RabbitMQ's 16 MiB limit, and more than the sockets between hold.
	)

	b := startBroker(t)

	// Under a memory alarm the broker stops reading a connection at its first publish, so each case has its own.
	open := func(name string) (*amqpqueue.Backend, queue.SendCloser) {
		b.provision(t, name, time.Second)

		backend := newBackend(t, b.config(), amqpqueue.Settings{RetryTiers: []time.Duration{time.Second}}, nil)

		sender, err := backend.OpenSender(t.Context())
		require.NoError(t, err)

		t.Cleanup(func() { _ = sender.Close(context.WithoutCancel(t.Context())) })

		return backend, sender
	}

	// returns checks that call, given a context ending after allowed, returns its error within a second of that.
	returns := func(name string, call func(ctx context.Context) error) {
		ctx, cancel := context.WithTimeout(t.Context(), allowed)
		defer cancel()

		done := make(chan error, 1)

		go func() { done <- call(ctx) }()

		select {
		case err := <-done:
			assert.ErrorIs(t, err, context.DeadlineExceeded, name) //nolint:testifylint // Off the test's goroutine.
		case <-time.After(allowed + time.Second):
			assert.Fail(t, "the call outlasted its context", name)
		}
	}

	_, sending := open("sending")
	_, closing := open("closing")
	backend, settling := open("settling")

	recv, err := backend.OpenReceiver(t.Context(), "settling",
		queue.ReceiveOptions{Concurrency: 1, HandlerTimeout: time.Minute})
	require.NoError(t, err)

	t.Cleanup(func() { _ = recv.Close(context.WithoutCancel(t.Context())) })

	body := bytes.Repeat([]byte("x"), large)

	require.NoError(t, settling.Send(t.Context(), "settling", queue.Message{ID: "m1", Body: body}))

	held := receiveFrom(t, recv)

	b.rabbitmqctlIdempotent(t, "set_vm_memory_high_watermark", "0")

	var wg sync.WaitGroup

	wg.Go(func() {
		returns("a send", func(ctx context.Context) error {
			return sending.Send(ctx, "sending", queue.Message{ID: "m1", Body: body})
		})
		returns("a send behind one still being written", func(ctx context.Context) error {
			return sending.Send(ctx, "sending", queue.Message{ID: "m2"})
		})
	})
	wg.Go(func() {
		returns("a settlement", func(ctx context.Context) error { return held.Retry(ctx, time.Second) })
	})
	wg.Go(func() {
		returns("a send before the close", func(ctx context.Context) error {
			return closing.Send(ctx, "closing", queue.Message{ID: "m1", Body: body})
		})
		returns("a close behind a send still being written", closing.Close)
	})
	wg.Wait()

	b.rabbitmqctlIdempotent(t, "set_vm_memory_high_watermark", "0.6")

	ctx, cancel := context.WithTimeout(t.Context(), eventually)
	defer cancel()

	require.NoError(t, sending.Send(ctx, "sending", queue.Message{ID: "m3"}), "sends resume once the alarm clears")
}

// errNoBroker is the failure a test's Provider returns in place of a connection.
var errNoBroker = errors.New("no broker")

func TestSendHalfConnectsAtAmqpclientDefaults(t *testing.T) {
	t.Parallel()

	var got []amqpclient.Spec

	backend, err := amqpqueue.New(amqpqueue.Settings{}, amqpqueue.Params{
		Config: amqpqueue.Config{Client: amqpclient.Config{Addrs: []string{"127.0.0.1:1"}, User: "queue"}},
		Provider: func(spec amqpclient.Spec, _ ...amqpclient.Option) (*rabbitmq.Conn, error) {
			got = append(got, spec)

			return nil, errNoBroker
		},
	})
	require.NoError(t, err)

	_, err = backend.OpenSender(t.Context())

	require.ErrorIs(t, err, errNoBroker)
	require.Len(t, got, 1)
	assert.Equal(t, []string{"127.0.0.1:1"}, got[0].Config.Addrs)
	assert.Zero(t, got[0].Settings, "the connection runs at amqpclient's default connect timeout, heartbeat and "+
		"reconnect interval")
}
