package queue_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/queue"
)

// memName is the name tests register a shared Memory under.
const memName = "mem"

// onMemory returns the options of an app whose broker main is on m, with main's runner.
func onMemory(m *queue.Memory, opts ...fx.Option) fx.Option {
	return fx.Options(append([]fx.Option{
		queue.Module,
		queue.ProvideBroker("main"),
		queue.ProvideBackend(memName, m.Factory),
		queue.ProvideRunner("main"),
	}, opts...)...)
}

// inMemory returns the options of an app whose broker main is on the memory backend.
func inMemory(opts ...fx.Option) fx.Option {
	return fx.Options(append([]fx.Option{
		queue.Module,
		queue.ProvideBroker("main"),
		queue.ProvideMemory(),
		provideConfig(queue.Config[noBackends]{"main": {Backend: "memory"}}),
	}, opts...)...)
}

// openMemory opens the orders queue on m, and its send half.
func openMemory(t *testing.T, m *queue.Memory) (queue.SendCloser, queue.Receiver) {
	t.Helper()

	r, err := m.OpenReceiver(t.Context(), "orders", queue.ReceiveOptions{})

	require.NoError(t, err)

	s, err := m.OpenSender(t.Context())

	require.NoError(t, err)

	return s, r
}

// receive takes the next delivery from r, failing the test when none comes.
func receive(t *testing.T, r queue.Receiver) queue.Delivery {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	d, err := r.Receive(ctx)

	require.NoError(t, err)

	return d
}

func TestMemorySingleProcess(t *testing.T) {
	t.Parallel()

	got := make(chan order, 1)
	a := start(t, inMemory(queue.ProvideRunner("main"), handle("orders", func(_ context.Context, o order) error {
		got <- o

		return nil
	})))

	require.NoError(t, a.Sender.Send(t.Context(), "orders", order{ID: 7}))

	select {
	case o := <-got:
		assert.Equal(t, order{ID: 7}, o)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the handler wasn't called")
	}
}

func TestMemoryQueueTheProcessDoesNotHandle(t *testing.T) {
	t.Parallel()

	a := start(t, inMemory(
		queue.ProvideRunner("main"),
		queue.DeclareQueue("main", "invoices"),
		handle("orders", func(context.Context, order) error { return nil }),
	))

	require.ErrorIs(t, a.Sender.Send(t.Context(), "invoices", order{ID: 7}), queue.ErrNoRoute)
}

func TestMemoryWithoutTheRunnerHasNoRoute(t *testing.T) {
	t.Parallel()

	a := start(t, inMemory(handle("orders", func(context.Context, order) error { return nil })))

	require.ErrorIs(t, a.Sender.Send(t.Context(), "orders", order{ID: 7}), queue.ErrNoRoute)
}

// mainAndScratch returns the options of an app whose brokers main and scratch each handle orders, on the backend opts
// register. Each handler sends its broker's name on got.
func mainAndScratch(got chan<- string, opts ...fx.Option) fx.Option {
	record := func(ctx context.Context, _ order) error {
		info, _ := queue.DeliveryFrom(ctx)

		got <- info.Broker

		return nil
	}

	return fx.Options(append([]fx.Option{
		queue.Module,
		queue.ProvideBroker("main"), queue.ProvideBroker("scratch"),
		handleOn("main", "orders", record), handleOn("scratch", "orders", record),
	}, opts...)...)
}

func TestMemoryBrokersKeepTheirMessagesApart(t *testing.T) {
	t.Parallel()

	got := make(chan string, 10)
	a := start(t, mainAndScratch(got, queue.ProvideMemory(),
		queue.ProvideRunner("main"), queue.ProvideRunner("scratch")))

	require.NoError(t, a.Sender.Send(t.Context(), "orders", order{ID: 1}))
	assert.Equal(t, "main", <-got)

	a.stop()
	assert.Empty(t, got, "scratch's handler isn't called")
}

func TestMemoryBrokerWhoseWorkerDoesNotRunHasNoRoute(t *testing.T) {
	t.Parallel()

	a := build(t, mainAndScratch(make(chan string, 10), queue.ProvideMemory(), queue.ProvideRunner("scratch")))

	require.ErrorIs(t, a.Sender.Send(t.Context(), "orders", order{ID: 1}), queue.ErrNoRoute,
		"scratch receives orders, and main's are apart from them")
}

func TestMemoryFactorySharesItsQueuesAcrossBrokers(t *testing.T) {
	t.Parallel()

	var m queue.Memory

	got := make(chan string, 10)
	a := build(t, mainAndScratch(got, queue.ProvideBackend(memName, m.Factory), queue.ProvideRunner("scratch")))

	a.run()

	require.NoError(t, a.Sender.Send(t.Context(), "orders", order{ID: 1}))
	assert.Equal(t, "scratch", <-got, "a message sent on main reaches whoever receives from the same Memory")
}

func TestMemoryDeliversACopy(t *testing.T) {
	t.Parallel()

	var m queue.Memory

	s, r := openMemory(t, &m)
	msg := queue.Message{
		ID:          "m1",
		ContentType: "application/json",
		Metadata:    map[string]string{"k": "v"},
		Body:        []byte(`{"id":1}`),
	}

	require.NoError(t, s.Send(t.Context(), "orders", msg))

	msg.Metadata["k"] = "changed"
	msg.Body[0] = 'x'

	d := receive(t, r)

	assert.Equal(t, 1, d.Attempt())
	assert.Equal(t, "m1", d.Message().ID)
	assert.Equal(t, "application/json", d.Message().ContentType)
	assert.Equal(t, "v", d.Message().Metadata["k"])
	assert.JSONEq(t, `{"id":1}`, string(d.Message().Body))
	require.NoError(t, d.Ack(t.Context()))
}

func TestMemoryRetryWaitsAndCountsTheAttempt(t *testing.T) {
	t.Parallel()

	var m queue.Memory

	s, r := openMemory(t, &m)

	require.NoError(t, s.Send(t.Context(), "orders", queue.Message{ID: "m1"}))

	d := receive(t, r)
	retried := time.Now()

	require.NoError(t, d.Retry(t.Context(), 50*time.Millisecond))

	d = receive(t, r)

	assert.GreaterOrEqual(t, time.Since(retried), 50*time.Millisecond)
	assert.Equal(t, 2, d.Attempt())
	assert.Equal(t, "m1", d.Message().ID)
}

func TestMemoryReleaseKeepsTheAttempt(t *testing.T) {
	t.Parallel()

	var m queue.Memory

	s, r := openMemory(t, &m)

	require.NoError(t, s.Send(t.Context(), "orders", queue.Message{ID: "m1"}))

	d := receive(t, r)

	require.NoError(t, d.Retry(t.Context(), 0))

	d = receive(t, r)

	require.Equal(t, 2, d.Attempt())
	require.NoError(t, d.Release(t.Context()))

	assert.Equal(t, 2, receive(t, r).Attempt())
}

func TestMemoryDeadLetters(t *testing.T) {
	t.Parallel()

	var m queue.Memory

	s, r := openMemory(t, &m)

	require.NoError(t, s.Send(t.Context(), "orders", queue.Message{ID: "m1", Body: []byte("x")}))
	require.NoError(t, receive(t, r).DeadLetter(t.Context(), "requested"))

	dead := m.DeadLetters("orders")

	require.Len(t, dead, 1)
	assert.Equal(t, "m1", dead[0].ID)
	assert.Empty(t, m.DeadLetters("invoices"))
}

func TestMemoryNoRouteBeforeAReceiverOpens(t *testing.T) {
	t.Parallel()

	var m queue.Memory

	s, err := m.OpenSender(t.Context())

	require.NoError(t, err)
	require.ErrorIs(t, s.Send(t.Context(), "orders", queue.Message{ID: "m1"}), queue.ErrNoRoute)
}

func TestMemoryReceiveReturnsWhenTheContextEnds(t *testing.T) {
	t.Parallel()

	var m queue.Memory

	_, r := openMemory(t, &m)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()

	_, err := r.Receive(ctx)

	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestMemoryConcurrentReceiversShareMessages(t *testing.T) {
	t.Parallel()

	const messages = 200

	var m queue.Memory

	s, r := openMemory(t, &m)
	r2, err := m.OpenReceiver(t.Context(), "orders", queue.ReceiveOptions{})

	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var (
		mu   sync.Mutex
		seen = map[string]int{}
		wg   sync.WaitGroup
	)

	for _, rcv := range []queue.Receiver{r, r, r2, r2} {
		wg.Go(func() {
			for {
				d, recvErr := rcv.Receive(ctx)
				if recvErr != nil {
					return
				}

				mu.Lock()
				seen[d.Message().ID]++
				mu.Unlock()
			}
		})
	}

	for i := range messages {
		wg.Go(func() {
			assert.NoError(t, s.Send(t.Context(), "orders", queue.Message{ID: fmt.Sprintf("m%d", i)}))
		})
	}

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()

		total := 0

		for _, n := range seen {
			total += n
		}

		return total == messages
	}, 5*time.Second, time.Millisecond)

	cancel()
	wg.Wait()

	for id, n := range seen {
		assert.Equal(t, 1, n, "%s delivered once", id)
	}
}

func TestMemoryTwoAppsOnOneMemory(t *testing.T) {
	t.Parallel()

	var m queue.Memory

	got := make(chan order, 1)

	start(t, onMemory(&m, handle("orders", func(_ context.Context, o order) error {
		got <- o

		return nil
	})))

	sender := start(t, onMemory(&m, queue.DeclareQueue("main", "orders")))

	require.NoError(t, sender.Sender.Send(t.Context(), "orders", order{ID: 3}))

	select {
	case o := <-got:
		assert.Equal(t, order{ID: 3}, o)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the handler wasn't called")
	}
}

func TestMemoryHandlerEditsDoNotReachLaterAttempts(t *testing.T) {
	t.Parallel()

	var m queue.Memory

	s, r := openMemory(t, &m)

	require.NoError(t, s.Send(t.Context(), "orders", queue.Message{
		ID:       "m1",
		Metadata: map[string]string{"k": "v"},
		Body:     []byte("body"),
	}))

	d := receive(t, r)
	d.Message().Metadata["k"] = "edited"
	d.Message().Body[0] = 'X'

	require.NoError(t, d.Release(t.Context()))

	d = receive(t, r)

	assert.Equal(t, "v", d.Message().Metadata["k"])
	assert.Equal(t, "body", string(d.Message().Body))

	d.Message().Metadata["k"] = "edited"

	require.NoError(t, d.Retry(t.Context(), 0))

	d = receive(t, r)

	assert.Equal(t, "v", d.Message().Metadata["k"])

	d.Message().Metadata["k"] = "edited"

	require.NoError(t, d.DeadLetter(t.Context(), "requested"))

	dead := m.DeadLetters("orders")

	require.Len(t, dead, 1)
	assert.Equal(t, "v", dead[0].Metadata["k"])

	dead[0].Metadata["k"] = "edited"

	assert.Equal(t, "v", m.DeadLetters("orders")[0].Metadata["k"], "DeadLetters hands out copies")
}

func TestMemoryNoRouteOnceTheLastReceiverCloses(t *testing.T) {
	t.Parallel()

	var m queue.Memory

	s, r := openMemory(t, &m)
	r2, err := m.OpenReceiver(t.Context(), "orders", queue.ReceiveOptions{})

	require.NoError(t, err)
	require.NoError(t, r.Close(t.Context()))
	require.NoError(t, r.Close(t.Context()), "closing twice counts once")
	require.NoError(t, s.Send(t.Context(), "orders", queue.Message{ID: "m1"}), "another receiver is still open")
	require.NoError(t, r2.Close(t.Context()))
	require.ErrorIs(t, s.Send(t.Context(), "orders", queue.Message{ID: "m2"}), queue.ErrNoRoute)

	r3, err := m.OpenReceiver(t.Context(), "orders", queue.ReceiveOptions{})

	require.NoError(t, err)
	assert.Equal(t, "m1", receive(t, r3).Message().ID, "queued messages wait for the next receiver")
}

// nothing checks no delivery arrives on r within a short wait.
func nothing(t *testing.T, r queue.Receiver, msgAndArgs ...any) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	_, err := r.Receive(ctx)

	require.ErrorIs(t, err, context.DeadlineExceeded, msgAndArgs...)
}

func TestMemoryAcknowledgedMessageNeverComesBack(t *testing.T) {
	t.Parallel()

	var m queue.Memory

	s, r := openMemory(t, &m)

	require.NoError(t, s.Send(t.Context(), "orders", queue.Message{ID: "m1"}))
	require.NoError(t, receive(t, r).Ack(t.Context()))
	nothing(t, r, "an acknowledged message")
}

func TestMemorySettlingAfterTheReceiverClosesTakesEffect(t *testing.T) {
	t.Parallel()

	// Memory has no lease, so nothing else can have taken a held delivery: settling it after its receiver closed
	// succeeds, with the settlement's effect, for the receiver opened next.
	for name, tc := range map[string]struct {
		settle func(context.Context, queue.Delivery) error
		check  func(t *testing.T, m *queue.Memory, next queue.Receiver)
	}{
		"ack": {
			settle: func(ctx context.Context, d queue.Delivery) error { return d.Ack(ctx) },
			check: func(t *testing.T, _ *queue.Memory, next queue.Receiver) {
				t.Helper()

				nothing(t, next, "the acknowledged message is forgotten")
			},
		},
		"retry": {
			settle: func(ctx context.Context, d queue.Delivery) error { return d.Retry(ctx, 0) },
			check: func(t *testing.T, _ *queue.Memory, next queue.Receiver) {
				t.Helper()

				d := receive(t, next)

				assert.Equal(t, "m1", d.Message().ID)
				assert.Equal(t, 2, d.Attempt(), "the next attempt")
			},
		},
		"release": {
			settle: func(ctx context.Context, d queue.Delivery) error { return d.Release(ctx) },
			check: func(t *testing.T, _ *queue.Memory, next queue.Receiver) {
				t.Helper()

				d := receive(t, next)

				assert.Equal(t, "m1", d.Message().ID)
				assert.Equal(t, 1, d.Attempt(), "the same attempt")
			},
		},
		"dead letter": {
			settle: func(ctx context.Context, d queue.Delivery) error { return d.DeadLetter(ctx, "requested") },
			check: func(t *testing.T, m *queue.Memory, next queue.Receiver) {
				t.Helper()

				dead := m.DeadLetters("orders")

				require.Len(t, dead, 1)
				assert.Equal(t, "m1", dead[0].ID)
				nothing(t, next, "the dead-lettered message is off the queue")
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var m queue.Memory

			s, r := openMemory(t, &m)

			require.NoError(t, s.Send(t.Context(), "orders", queue.Message{ID: "m1"}))

			held := receive(t, r)

			require.NoError(t, r.Close(t.Context()))
			require.NoError(t, tc.settle(t.Context(), held))

			next, err := m.OpenReceiver(t.Context(), "orders", queue.ReceiveOptions{})

			require.NoError(t, err)
			tc.check(t, &m, next)
		})
	}
}
