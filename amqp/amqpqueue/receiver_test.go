package amqpqueue_test

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/amqp/amqpqueue"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/queue"
)

func TestProvisionedQueueIsLeftUnchanged(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{})

	h.send(t, "orders", "m1")
	assert.Equal(t, "m1", h.receive(t).Message().ID)

	ch := b.raw(t)

	// A passive declare with different arguments would fail; redeclaring with the README's arguments only succeeds
	// when the queue still has exactly them.
	_, err := ch.QueueDeclare("orders", true, false, false, false, queueArgs("orders"))
	require.NoError(t, err, "the queue keeps its provisioned arguments")
}

func TestMissingQueueFailsOpeningByName(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	backend := newBackend(t, b.config(), amqpqueue.Settings{}, nil)

	sender, err := backend.OpenSender(t.Context())
	require.NoError(t, err)

	t.Cleanup(func() { _ = sender.Close(context.WithoutCancel(t.Context())) })

	_, err = backend.OpenReceiver(
		t.Context(),
		"orders",
		queue.ReceiveOptions{Concurrency: 1, HandlerTimeout: time.Minute},
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), `"orders"`)

	ch := b.raw(t)
	_, err = ch.QueueDeclarePassive("orders", true, false, false, false, nil)

	require.Error(t, err, "no queue was created")
}

func TestOpeningTheReceiverNeedsTheSendHalf(t *testing.T) {
	t.Parallel()

	backend := newBackend(
		t,
		amqpqueue.Config{Client: amqpclient.Config{Addrs: []string{"127.0.0.1:1"}, User: "queue"}},
		amqpqueue.Settings{},
		nil,
	)

	_, err := backend.OpenReceiver(t.Context(), "orders", queue.ReceiveOptions{Concurrency: 1})

	require.ErrorIs(t, err, amqpqueue.ErrSendNotOpen)
}

func TestDelayedRetryWaitsOnTheBroker(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{})

	h.send(t, "orders", "m1")

	d := h.receive(t)

	require.Equal(t, 1, d.Attempt())

	retried := time.Now()

	require.NoError(t, d.Retry(t.Context(), 3*time.Second))

	d = h.receive(t)

	assert.GreaterOrEqual(t, time.Since(retried), 4*time.Second, "3s rounds up to the 4s tier")
	assert.Equal(t, 2, d.Attempt())
	assert.Equal(t, "m1", d.Message().ID)
	assert.Equal(t, map[string]string{"tenant": "acme"}, d.Message().Metadata)
	require.NoError(t, d.Ack(t.Context()))
}

func TestShortRetryDoesntWaitBehindALongOne(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{})

	h.send(t, "orders", "long")
	require.NoError(t, h.receive(t).Retry(t.Context(), 60*time.Second))

	h.send(t, "orders", "short")

	d := h.receive(t)

	require.Equal(t, "short", d.Message().ID)

	retried := time.Now()

	require.NoError(t, d.Retry(t.Context(), time.Second))

	d = h.receive(t)

	assert.Equal(t, "short", d.Message().ID)
	assert.Less(t, time.Since(retried), 10*time.Second, "the 1s retry didn't wait for the 64s one")
}

func TestDelayBeyondTheTiersIsCapped(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders", time.Second, 2*time.Second)

	logs := &recorder{}
	h := openHalvesWith(
		t,
		b.config(),
		amqpqueue.Settings{RetryTiers: []time.Duration{time.Second, 2 * time.Second}},
		queue.ReceiveOptions{},
		slog.New(logs),
	)

	h.send(t, "orders", "m1")
	h.send(t, "orders", "m2")

	for range 2 {
		d := h.receive(t)

		require.NoError(t, d.Retry(t.Context(), 10*time.Second))
	}

	retried := time.Now()

	for range 2 {
		d := h.receive(t)

		assert.Equal(t, 2, d.Attempt())
		require.NoError(t, d.Ack(t.Context()))
	}

	assert.GreaterOrEqual(t, time.Since(retried), time.Second)
	assert.Less(t, time.Since(retried), 8*time.Second, "waited on the 2s tier, not 10s")
	assert.Equal(t, 1, logs.count("queue retry delay capped at the longest retry tier"), "logged once per queue")
}

func TestRetryZeroGoesStraightBack(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{})

	h.send(t, "orders", "m1")
	require.NoError(t, h.receive(t).Retry(t.Context(), 0))

	assert.Equal(t, 2, h.receive(t).Attempt())
}

func TestDeadLetterLandsInTheDLQ(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{})

	h.send(t, "orders", "m1")
	require.NoError(t, h.receive(t).DeadLetter(t.Context(), "permanent: bad order"))

	ch := b.raw(t)
	dead := b.get(t, ch, "orders.dlq")

	assert.Equal(t, "m1", dead.MessageId)
	assert.Equal(t, "application/json", dead.ContentType)
	assert.JSONEq(t, `{"id":1}`, string(dead.Body))
	assert.Equal(t, "permanent: bad order", dead.Headers["x-dead-letter-reason"])
	assert.Equal(t, "acme", dead.Headers["tenant"])
	assert.Zero(t, depth(t, ch, "orders"), "no longer on its queue")
}

func TestReleaseKeepsTheAttempt(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{})

	h.send(t, "orders", "m1")
	require.NoError(t, h.receive(t).Retry(t.Context(), 0))

	d := h.receive(t)

	require.Equal(t, 2, d.Attempt())
	require.NoError(t, d.Release(t.Context()))

	assert.Equal(t, 2, h.receive(t).Attempt())
}

func TestRedeliveryAfterADroppedConnectionCountsOnce(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{})

	h.send(t, "orders", "m1")
	require.NoError(t, h.receive(t).Retry(t.Context(), 0))

	held := h.receive(t)

	require.Equal(t, 2, held.Attempt())

	b.dropConnections(t)

	d := h.receive(t)

	assert.Equal(t, "m1", d.Message().ID)
	assert.Equal(t, 3, d.Attempt(), "the redelivered copy counts the broker's redelivery")

	err := held.Ack(t.Context())

	require.ErrorIs(t, err, queue.ErrLeaseLost, "settling a delivery from a dropped channel")
	require.NoError(t, d.Ack(t.Context()))
}

func TestRedeliveryThenRetryDoesntDoubleCount(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{})

	h.send(t, "orders", "m1")

	held := h.receive(t)

	require.Equal(t, 1, held.Attempt())

	b.dropConnections(t)

	d := h.receive(t)

	require.Equal(t, 2, d.Attempt())
	require.NoError(t, d.Retry(t.Context(), 0))

	assert.Equal(t, 3, h.receive(t).Attempt())
}

func TestADeliveryWhoseChannelDroppedIsntReceived(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	l := b.link(t)
	h := openHalves(t, l.config(), queue.ReceiveOptions{})

	h.send(t, "orders", "m1")

	held := h.receive(t)

	// The second drop takes back the copy fetched while the worker was still busy with the first.
	l.flap(t)
	l.flap(t)

	require.ErrorIs(t, held.Ack(t.Context()), queue.ErrLeaseLost)

	d := h.receive(t)

	assert.Equal(t, 3, d.Attempt(), "the copy fetched last, not the one the broker took back")
	require.NoError(t, d.Ack(t.Context()))
}

func TestDeliveriesWhoseChannelDroppedStopWaiting(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	var rec recorder

	l := b.link(t)
	h := openHalvesWith(t, l.config(), amqpqueue.Settings{}, queue.ReceiveOptions{}, slog.New(&rec))

	h.send(t, "orders", "m1")
	h.receive(t)
	l.flap(t)
	l.flap(t)
	require.NoError(t, h.recv.Close(t.Context()))

	assert.Zero(t, rec.count("handing back a queue message on close"),
		"only the live copy was still waiting for the worker, and the broker took it back")
}

func TestAMessageFetchedBeforeItsWorkerIsFreeKeepsItsTimeout(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	l := b.link(t)
	backend := newBackend(t, l.config(), amqpqueue.Settings{}, nil)

	amqpqueue.SetConsumerTimeoutMargin(backend, 0)

	sender, err := backend.OpenSender(t.Context())
	require.NoError(t, err)

	t.Cleanup(func() { _ = sender.Close(context.WithoutCancel(t.Context())) })

	recv, err := backend.OpenReceiver(
		t.Context(),
		"orders",
		queue.ReceiveOptions{Concurrency: 1, HandlerTimeout: 3 * time.Second},
	)
	require.NoError(t, err)

	t.Cleanup(func() { _ = recv.Close(context.WithoutCancel(t.Context())) })

	h := halves{backend: backend, sender: sender, recv: recv}

	h.send(t, "orders", "m1")
	h.receive(t)
	l.flap(t)

	// The worker finishes with the copy the drop took back, then handles the next for most of its 3s: together longer.
	time.Sleep(2 * time.Second)

	d := h.receive(t)

	time.Sleep(2 * time.Second)

	require.NoError(t, d.Ack(t.Context()), "the wait for the worker didn't use up the handler's time")
}

func TestHandlerOutlastsALoweredConsumerTimeout(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")
	b.provision(t, "control")
	b.rabbitmqctlIdempotent(t, "set_policy", "consumer-timeout", "^(orders|control)$", `{"consumer-timeout":5000}`,
		"--apply-to", "queues")

	h := openHalves(t, b.config(), queue.ReceiveOptions{HandlerTimeout: time.Second})

	h.send(t, "orders", "m1")
	h.send(t, "control", "c1")

	// A plain consumer without the argument holds the control message under the lowered timeout.
	control := b.raw(t)

	require.NoError(t, control.Qos(1, 0, false))

	msgs, err := control.Consume("control", "", false, false, false, false, nil)
	require.NoError(t, err)

	<-msgs

	d := h.receive(t)

	time.Sleep(20 * time.Second)

	ch := b.raw(t)

	// RabbitMQ 4.3 cancels a consumer past its timeout and returns its message to the queue.
	require.Equal(t, 1, depth(t, ch, "control"), "the broker took back the control message under the lowered timeout")
	assert.Zero(t, depth(t, ch, "orders"), "the handler's message wasn't taken back")
	require.NoError(t, d.Ack(t.Context()))
	h.none(t, time.Second)
}

func TestPolicyKeepsAHeldMessageOnABrokerBefore43(t *testing.T) {
	t.Parallel()

	b := startLegacyBroker(t)
	b.provision(t, "orders")
	b.provision(t, "control")

	// The README's policy for a broker before 4.3: at least twice the longest handler timeout plus a minute, on orders
	// only.
	const handlerTimeout = 10 * time.Second

	b.rabbitmqctlIdempotent(
		t,
		"set_policy",
		"consumer-timeout",
		"^orders$",
		`{"consumer-timeout":`+strconv.Itoa(
			int((2*handlerTimeout+time.Minute).Milliseconds()),
		)+`}`,
		"--apply-to",
		"queues",
	)

	opts := queue.ReceiveOptions{Concurrency: 1, HandlerTimeout: handlerTimeout}
	h := openHalves(t, b.config(), opts)

	control, err := h.backend.OpenReceiver(t.Context(), "control", opts)
	require.NoError(t, err)

	t.Cleanup(func() { _ = control.Close(context.WithoutCancel(t.Context())) })

	h.send(t, "orders", "m1")
	h.send(t, "control", "c1")

	held := h.receive(t)
	heldControl := receiveFrom(t, control)

	require.Equal(t, 1, heldControl.Attempt())

	// Hold both past the node's timeout and the tick that enforces it.
	time.Sleep(legacyConsumerTimeout + 3*time.Second)

	// Without the policy, the broker closed the control consumer's channel, taking its message back.
	require.ErrorIs(t, heldControl.Ack(t.Context()), queue.ErrLeaseLost)
	assert.Equal(t, 2, receiveFrom(t, control).Attempt(), "the control message came back as the next attempt")

	// The policy kept the held message: its acknowledgement succeeds and it's never redelivered.
	require.NoError(t, held.Ack(t.Context()))
	h.none(t, time.Second)
}

func TestAttemptHeadersDroppedOnRepublish(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{})

	h.send(t, "orders", "m1")

	held := h.receive(t)

	b.dropConnections(t)

	d := h.receive(t)

	require.Equal(t, 2, d.Attempt())

	_ = held

	require.NoError(t, d.DeadLetter(t.Context(), "requested"))

	dead := b.get(t, b.raw(t), "orders.dlq")

	for k := range dead.Headers {
		assert.False(t, strings.HasPrefix(k, "x-acquired") || k == "x-delivery-count" || k == "x-death",
			"broker header %s kept", k)
	}

	assert.EqualValues(t, 2, dead.Headers["x-attempt"])
}

func TestREADMEDefinitionsProvisionAQueue(t *testing.T) {
	t.Parallel()

	b := startBroker(t)

	require.NoError(
		t,
		b.ctr.CopyFileToContainer(t.Context(), "testdata/definitions.json", "/tmp/definitions.json", 0o644),
	)
	b.rabbitmqctlIdempotent(t, "import_definitions", "/tmp/definitions.json")

	h := openHalves(t, b.config(), queue.ReceiveOptions{})

	h.send(t, "orders", "m1")
	require.NoError(t, h.receive(t).Retry(t.Context(), time.Second))

	d := h.receive(t)

	assert.Equal(t, 2, d.Attempt())
	require.NoError(t, d.DeadLetter(t.Context(), "requested"))
	assert.Equal(t, "m1", b.get(t, b.raw(t), "orders.dlq").MessageId)
}

func TestLeastPermissions(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")
	b.rabbitmqctl(t, "add_user", "worker", "worker-s3cret")
	b.rabbitmqctlIdempotent(t, "set_permissions", "-p", "/", "worker", "^$", `^amq\.default$`, "^orders$")

	cfg := b.config()
	cfg.Client.User = "worker"
	cfg.Client.Password = configvalue.Literal("worker-s3cret")

	h := openHalves(t, cfg, queue.ReceiveOptions{})

	h.send(t, "orders", "m1")
	require.NoError(t, h.receive(t).Retry(t.Context(), time.Second))

	d := h.receive(t)

	assert.Equal(t, 2, d.Attempt())
	require.NoError(t, d.DeadLetter(t.Context(), "requested"))
	assert.Equal(t, "m1", b.get(t, b.raw(t), "orders.dlq").MessageId)
}

// none checks no delivery arrives on h within wait.
func (h halves) none(t *testing.T, wait time.Duration) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()

	d, err := h.recv.Receive(ctx)
	if err == nil {
		require.FailNow(t, "an extra copy arrived", "id %s, attempt %d", d.Message().ID, d.Attempt())
	}
}

func TestSettlingAcrossADroppedChannelMakesNoCopy(t *testing.T) {
	t.Parallel()

	for name, settle := range map[string]func(context.Context, queue.Delivery) error{
		"retry":       func(ctx context.Context, d queue.Delivery) error { return d.Retry(ctx, time.Second) },
		"dead letter": func(ctx context.Context, d queue.Delivery) error { return d.DeadLetter(ctx, "requested") },
		"release":     func(ctx context.Context, d queue.Delivery) error { return d.Release(ctx) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			b := startBroker(t)
			b.provision(t, "orders")

			h := openHalves(t, b.config(), queue.ReceiveOptions{})

			h.send(t, "orders", "m1")

			held := h.receive(t)

			b.dropConnections(t)

			redelivered := h.receive(t)

			require.ErrorIs(t, settle(t.Context(), held), queue.ErrLeaseLost)
			require.NoError(t, redelivered.Ack(t.Context()))
			h.none(t, 3*time.Second)
			assert.Zero(t, depth(t, b.raw(t), "orders.dlq"))
		})
	}
}

func TestFailedRepublishHandsTheDeliveryBack(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{})

	h.send(t, "orders", "m1")

	d := h.receive(t)
	ctx, cancel := context.WithCancel(t.Context())

	cancel()

	require.Error(t, d.Retry(ctx, time.Second), "the copy couldn't be published")

	again := h.receive(t)

	assert.Equal(t, "m1", again.Message().ID)
	assert.Equal(
		t,
		2,
		again.Attempt(),
		"handed back as a redelivery, so a settlement that keeps failing uses attempts up",
	)
	require.NoError(t, again.Ack(t.Context()))
	h.none(t, 3*time.Second)
}

func TestStopWithPrefetchedMessagesKeepsTheirAttempt(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	first := openHalves(t, b.config(), queue.ReceiveOptions{Concurrency: 2})

	first.send(t, "orders", "m1")
	first.send(t, "orders", "m2")

	// Both reach the consumer's goroutines, which hold them waiting for a Receive that never comes.
	waitDepth(t, b.raw(t), 0)
	require.NoError(t, first.recv.Close(t.Context()))

	second := openHalves(t, b.config(), queue.ReceiveOptions{Concurrency: 2})

	for range 2 {
		d := second.receive(t)

		assert.Equal(t, 1, d.Attempt(), "%s: handed back on stop without using an attempt", d.Message().ID)
		require.NoError(t, d.Ack(t.Context()))
	}
}

func TestXPrefixedMetadataRoundTrips(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{})

	require.NoError(t, h.sender.Send(t.Context(), "orders", queue.Message{
		ID:          "m1",
		ContentType: "application/json",
		Metadata:    map[string]string{"x-b3-traceid": "463ac35c9f6413ad", "x-b3-spanid": "a2fb4a1d1a96d312"},
		Body:        []byte(`{}`),
	}))

	assert.Equal(t, map[string]string{"x-b3-traceid": "463ac35c9f6413ad", "x-b3-spanid": "a2fb4a1d1a96d312"},
		h.receive(t).Message().Metadata)
}

func TestBrokerCancelledConsumerResumes(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	backend := newBackend(t, b.config(), amqpqueue.Settings{}, nil)

	amqpqueue.SetConsumerTimeoutMargin(backend, 0)

	sender, err := backend.OpenSender(t.Context())
	require.NoError(t, err)

	t.Cleanup(func() { _ = sender.Close(context.WithoutCancel(t.Context())) })

	recv, err := backend.OpenReceiver(
		t.Context(),
		"orders",
		queue.ReceiveOptions{Concurrency: 1, HandlerTimeout: time.Second},
	)
	require.NoError(t, err)

	t.Cleanup(func() { _ = recv.Close(context.WithoutCancel(t.Context())) })

	h := halves{backend: backend, sender: sender, recv: recv}

	h.send(t, "orders", "m1")

	held := h.receive(t)

	// Holding m1 past its 2s consumer timeout makes the broker cancel the consumer and take m1 back; go-rabbitmq
	// resumes the consumer on a new channel.
	time.Sleep(10 * time.Second)

	h.send(t, "orders", "m2")

	seen := map[string]bool{}

	require.Eventually(t, func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		d, recvErr := recv.Receive(ctx)
		if recvErr != nil {
			return false
		}

		ackErr := d.Ack(t.Context())

		// While nothing received, m1's redeliveries outlasted the 2s timeout in go-rabbitmq's handler too, and the one
		// waiting now can do so just as it's received; m2, received at once, settles.
		if d.Message().ID == "m2" {
			require.NoError(t, ackErr)

			seen["m2"] = true
		} else if ackErr != nil {
			require.ErrorIs(t, ackErr, queue.ErrLeaseLost)
		}

		return seen["m2"]
	}, eventually, 10*time.Millisecond, "the resumed consumer receives")

	require.ErrorIs(t, held.Ack(t.Context()), queue.ErrLeaseLost, "the broker took m1 back")
}

func TestMessageArrivingAsCloseBeginsKeepsItsAttempt(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	first := openHalves(t, b.config(), queue.ReceiveOptions{})

	first.send(t, "orders", "m1")
	require.NoError(t, first.receive(t).Ack(t.Context()))

	closed := make(chan error, 1)

	go func() { closed <- first.recv.Close(context.WithoutCancel(t.Context())) }()

	first.send(t, "orders", "m2")
	require.NoError(t, <-closed)

	second := openHalves(t, b.config(), queue.ReceiveOptions{})
	d := second.receive(t)

	assert.Equal(t, "m2", d.Message().ID)
	assert.Equal(t, 1, d.Attempt(), "a message arriving as the receiver closed doesn't use up an attempt")
}

func TestRepublishKeepsAnotherProducersProperties(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{})
	ch := b.raw(t)

	require.NoError(t, ch.PublishWithContext(t.Context(), "", "orders", false, false, amqp.Publishing{
		MessageId:       "m1",
		ContentType:     "application/json",
		ContentEncoding: "gzip",
		CorrelationId:   "corr-1",
		ReplyTo:         "replies",
		Type:            "order.placed",
		AppId:           "checkout",
		Priority:        3,
		Body:            []byte(`{}`),
	}))
	require.NoError(t, h.receive(t).Retry(t.Context(), time.Second))
	require.NoError(t, h.receive(t).DeadLetter(t.Context(), "requested"))

	dead := b.get(t, ch, "orders.dlq")

	assert.Equal(t, "m1", dead.MessageId)
	assert.Equal(t, "gzip", dead.ContentEncoding)
	assert.Equal(t, "corr-1", dead.CorrelationId)
	assert.Equal(t, "replies", dead.ReplyTo)
	assert.Equal(t, "order.placed", dead.Type)
	assert.Equal(t, "checkout", dead.AppId)
	assert.Equal(t, uint8(3), dead.Priority)
}

func TestRepublishDropsAnotherProducersCC(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{})
	ch := b.raw(t)

	_, err := ch.QueueDeclare("audit", true, false, false, false, nil)
	require.NoError(t, err)

	require.NoError(t, ch.PublishWithContext(t.Context(), "", "audit", false, false, amqp.Publishing{
		MessageId: "m1",
		Headers:   amqp.Table{"CC": []any{"orders"}, "tenant": "acme"},
		Body:      []byte(`{}`),
	}))

	first := h.receive(t)
	began := time.Now()

	require.NoError(t, first.Retry(t.Context(), time.Second))

	second := h.receive(t)

	assert.GreaterOrEqual(t, time.Since(began), time.Second, "the copy only waited on the retry queue")
	require.NoError(t, second.DeadLetter(t.Context(), "requested"))
	h.none(t, 2*time.Second)

	dead := b.get(t, ch, "orders.dlq")

	assert.NotContains(t, dead.Headers, "CC")
	assert.Equal(t, "acme", dead.Headers["tenant"], "the producer's other headers stay")
	assert.Equal(t, 1, depth(t, ch, "audit"), "only the producer's own copy")
}

func TestReceiveReturnsWhenItsContextEnds(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{})

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	_, err := h.recv.Receive(ctx)

	require.ErrorIs(t, err, context.DeadlineExceeded, "an empty queue")
}

func TestReceiverFetchesNoMoreAheadThanItsConcurrency(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{Concurrency: 2})

	for _, id := range []string{"m1", "m2", "m3"} {
		h.send(t, "orders", id)
	}

	ch := b.raw(t)

	// Nothing is received, so the receiver holds what it fetched: two, its concurrency, leaving one ready.
	waitDepth(t, ch, 1)
	time.Sleep(time.Second)
	assert.Equal(t, 1, depth(t, ch, "orders"), "still one ready")
}

func TestConcurrentReceivesGetEveryMessageOnce(t *testing.T) {
	t.Parallel()

	const (
		messages    = 100
		concurrency = 4
	)

	b := startBroker(t)
	b.provision(t, "orders")

	h := openHalves(t, b.config(), queue.ReceiveOptions{Concurrency: concurrency})

	for i := range messages {
		h.send(t, "orders", "m"+strconv.Itoa(i))
	}

	var (
		mu      sync.Mutex
		seen    = map[string]int{}
		ackErrs []error
		wg      sync.WaitGroup
	)

	ctx, cancel := context.WithTimeout(t.Context(), eventually)
	defer cancel()

	for range concurrency {
		wg.Go(func() {
			for {
				d, err := h.recv.Receive(ctx)
				if err != nil {
					return
				}

				ackErr := d.Ack(ctx)

				mu.Lock()

				seen[d.Message().ID]++

				if ackErr != nil {
					ackErrs = append(ackErrs, ackErr)
				}

				if len(seen) == messages {
					cancel()
				}

				mu.Unlock()
			}
		})
	}

	wg.Wait()

	require.Len(t, seen, messages, "every message received")

	for id, n := range seen {
		assert.Equal(t, 1, n, "%s received once", id)
	}

	assert.Empty(t, ackErrs)
	h.none(t, time.Second)
}

func TestClosingReturnsAtItsContextInAnOutage(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	for name, drop := range map[string]bool{"on a half-open connection": false, "while reconnecting": true} {
		for _, half := range []string{"receiver", "sender"} {
			t.Run(half+" "+name, func(t *testing.T) {
				t.Parallel()

				l := b.link(t)
				h := openHalves(t, l.config(), queue.ReceiveOptions{})

				// Runs before the halves' own closing, which would wait the outage out.
				t.Cleanup(func() { l.setDown(true) })

				l.cutOff(drop)

				if drop {
					require.Eventually(t, func() bool { return l.dials.Load() >= 2 }, eventually, time.Millisecond,
						"both halves are dialling again")
				}

				closing := h.recv.Close

				if half == "sender" {
					closing = h.sender.Close
				}

				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()

				closed := make(chan error, 1)

				go func() { closed <- closing(ctx) }()

				select {
				case err := <-closed:
					require.ErrorIs(t, err, context.DeadlineExceeded)
				case <-time.After(3 * time.Second):
					require.FailNow(t, "closing outlasted its context")
				}
			})
		}
	}
}

func TestClosingAfterTheConnectionDroppedSucceeds(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	l := b.link(t)
	h := openHalves(t, l.config(), queue.ReceiveOptions{})

	l.setDown(true)

	ctx, cancel := context.WithTimeout(t.Context(), eventually)
	defer cancel()

	require.Eventually(t, func() bool { return l.dials.Load() >= 2 }, eventually, time.Millisecond,
		"both halves have noticed, and are dialling again")

	require.NoError(t, h.recv.Close(ctx), "a connection already gone is closed")
	require.NoError(t, h.sender.Close(ctx), "a connection already gone is closed")
}

func TestSettlingAfterTheReceiverClosesFailsAsLeaseLost(t *testing.T) {
	t.Parallel()

	for name, settle := range map[string]func(context.Context, queue.Delivery) error{
		"ack":         func(ctx context.Context, d queue.Delivery) error { return d.Ack(ctx) },
		"retry":       func(ctx context.Context, d queue.Delivery) error { return d.Retry(ctx, time.Second) },
		"release":     func(ctx context.Context, d queue.Delivery) error { return d.Release(ctx) },
		"dead letter": func(ctx context.Context, d queue.Delivery) error { return d.DeadLetter(ctx, "requested") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			b := startBroker(t)
			b.provision(t, "orders")

			opts := queue.ReceiveOptions{Concurrency: 1, HandlerTimeout: time.Minute}
			h := openHalves(t, b.config(), opts)

			h.send(t, "orders", "m1")

			held := h.receive(t)

			require.NoError(t, h.recv.Close(t.Context()))
			require.ErrorIs(t, settle(t.Context(), held), queue.ErrLeaseLost)

			next, err := h.backend.OpenReceiver(t.Context(), "orders", opts)
			require.NoError(t, err)

			t.Cleanup(func() { _ = next.Close(context.WithoutCancel(t.Context())) })

			again := halves{backend: h.backend, sender: h.sender, recv: next}
			d := again.receive(t)

			assert.Equal(t, "m1", d.Message().ID)
			assert.Equal(t, 2, d.Attempt(), "the broker's redelivery after the closed connection")
			require.NoError(t, d.Ack(t.Context()))

			// The settlement published nothing: no copy in the dead-letter queue, none back from a retry queue.
			again.none(t, 3*time.Second)
			assert.Zero(t, depth(t, b.raw(t), "orders.dlq"))
		})
	}
}
