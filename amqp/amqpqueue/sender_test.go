package amqpqueue_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wagslane/go-rabbitmq"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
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
