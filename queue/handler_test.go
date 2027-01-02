package queue_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.uber.org/fx"
	"google.golang.org/protobuf/types/known/typepb"

	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/queue"
)

// policy is the resolved policy decide's tests use: five attempts, a 1s delay capped at 5s, dead-lettering.
var policy = queue.Policy{
	HandlerTimeout: time.Minute,
	MaxAttempts:    5,
	RetryDelay:     time.Second,
	RetryMaxDelay:  5 * time.Second,
	OnExhausted:    queue.OnExhaustedDeadLetter,
}

func TestDecideRowsInOrder(t *testing.T) {
	t.Parallel()

	permanent := &categorized{category: faults.Constraint}
	tests := []struct {
		name   string
		result queue.Result
		want   queue.Outcome
	}{
		{
			name:   "a lost lease settles nothing, even after success",
			result: queue.Result{LeaseLost: true},
			want:   queue.Outcome{Settlement: "none"},
		},
		{
			name:   "a lost lease settles nothing, even when stopped",
			result: queue.Result{LeaseLost: true, Stopped: true, Err: errBroken},
			want:   queue.Outcome{Settlement: "none"},
		},
		{
			name:   "stopped with the cut-off's cancellation releases",
			result: queue.Result{Stopped: true, Err: fmt.Errorf("fetching: %w", context.Canceled)},
			want:   queue.Outcome{Settlement: "release"},
		},
		{
			name:   "stopped with a requested dead letter dead-letters",
			result: queue.Result{Stopped: true, Err: fmt.Errorf("%w", queue.ErrDeadLetter)},
			want:   queue.Outcome{Settlement: "dead_letter", DeadLetter: "requested"},
		},
		{
			name:   "stopped with a requested drop drops",
			result: queue.Result{Stopped: true, Err: queue.ErrDrop},
			want:   queue.Outcome{Settlement: "ack", Dropped: "requested"},
		},
		{
			name:   "stopped with a permanent fault dead-letters",
			result: queue.Result{Stopped: true, Err: permanent},
			want:   queue.Outcome{Settlement: "dead_letter", DeadLetter: "permanent"},
		},
		{
			name:   "stopped with cancellation in a client's own form releases",
			result: queue.Result{Stopped: true, Err: fmt.Errorf("rpc error: code = Canceled: %w", context.Canceled)},
			want:   queue.Outcome{Settlement: "release"},
		},
		{
			name:   "stopped with another error releases",
			result: queue.Result{Stopped: true, Err: errBroken},
			want:   queue.Outcome{Settlement: "release"},
		},
		{
			name:   "stopped with a panic releases",
			result: queue.Result{Stopped: true, Err: queue.ErrHandlerPanic},
			want:   queue.Outcome{Settlement: "release"},
		},
		{
			name:   "stopped with a timeout releases",
			result: queue.Result{Stopped: true, Err: queue.ErrHandlerTimeout},
			want:   queue.Outcome{Settlement: "release"},
		},
		{
			name:   "stopped with a retry request retries after its delay",
			result: queue.Result{Stopped: true, Err: queue.Retry(30 * time.Second)},
			want:   queue.Outcome{Settlement: "retry", After: 30 * time.Second},
		},
		{
			name:   "stopped with an undecodable body dead-letters",
			result: queue.Result{Stopped: true, Err: queue.ErrInvalidJSON, Undecodable: true},
			want:   queue.Outcome{Settlement: "dead_letter", DeadLetter: "undecodable"},
		},
		{
			name:   "stopped with success acks",
			result: queue.Result{Stopped: true},
			want:   queue.Outcome{Settlement: "ack"},
		},
		{name: "success acks", want: queue.Outcome{Settlement: "ack"}},
		{
			name:   "a drop acks, even when the error is permanent",
			result: queue.Result{Err: fmt.Errorf("%w: %w", queue.ErrDrop, permanent)},
			want:   queue.Outcome{Settlement: "ack", Dropped: "requested"},
		},
		{
			name:   "a dead letter, even beside a retry request",
			result: queue.Result{Err: errors.Join(queue.ErrDeadLetter, queue.Retry(time.Hour))},
			want:   queue.Outcome{Settlement: "dead_letter", DeadLetter: "requested"},
		},
		{
			name:   "a retry request wins over a permanent category",
			result: queue.Result{Err: errors.Join(queue.Retry(30*time.Second), permanent)},
			want:   queue.Outcome{Settlement: "retry", After: 30 * time.Second},
		},
		{
			name:   "an undecodable body dead-letters",
			result: queue.Result{Err: errBroken, Undecodable: true},
			want:   queue.Outcome{Settlement: "dead_letter", DeadLetter: "undecodable"},
		},
		{
			name:   "no decoder dead-letters",
			result: queue.Result{Err: queue.ErrNoDecoder},
			want:   queue.Outcome{Settlement: "dead_letter", DeadLetter: "undecodable"},
		},
		{
			name:   "invalid json dead-letters",
			result: queue.Result{Err: queue.ErrInvalidJSON},
			want:   queue.Outcome{Settlement: "dead_letter", DeadLetter: "undecodable"},
		},
		{
			name:   "an unclassified error retries after the backoff",
			result: queue.Result{Err: errBroken},
			want:   queue.Outcome{Settlement: "retry", After: time.Second},
		},
		{
			name:   "a panic retries",
			result: queue.Result{Err: queue.ErrHandlerPanic},
			want:   queue.Outcome{Settlement: "retry", After: time.Second},
		},
		{
			name:   "a timeout retries",
			result: queue.Result{Err: queue.ErrHandlerTimeout},
			want:   queue.Outcome{Settlement: "retry", After: time.Second},
		},
	}

	for _, category := range []faults.Category{faults.Constraint, faults.Input, faults.Missing, faults.Denied} {
		tests = append(tests, struct {
			name   string
			result queue.Result
			want   queue.Outcome
		}{
			name:   category.String() + " dead-letters",
			result: queue.Result{Err: fmt.Errorf("saving: %w", &categorized{category: category})},
			want:   queue.Outcome{Settlement: "dead_letter", DeadLetter: "permanent"},
		})
	}

	for _, category := range []faults.Category{
		faults.Unknown, faults.Contention, faults.Capacity, faults.Unavailable, faults.Timeout,
	} {
		tests = append(tests, struct {
			name   string
			result queue.Result
			want   queue.Outcome
		}{
			name:   category.String() + " retries",
			result: queue.Result{Err: &categorized{category: category}},
			want:   queue.Outcome{Settlement: "retry", After: time.Second},
		})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, queue.Decide(policy, 1, tt.result))
		})
	}
}

func TestDecideBackoff(t *testing.T) {
	t.Parallel()

	for attempt, want := range map[int]time.Duration{
		1: time.Second,
		2: 2 * time.Second,
		3: 4 * time.Second,
		4: 5 * time.Second,
	} {
		assert.Equal(t, want, queue.Decide(policy, attempt, queue.Result{Err: errBroken}).After, "attempt %d", attempt)
	}

	p := policy
	p.MaxAttempts = 100

	assert.Equal(t, 5*time.Second, queue.Decide(p, 90, queue.Result{Err: errBroken}).After, "no overflow")
}

func TestDecideExhaustion(t *testing.T) {
	t.Parallel()

	p := policy
	p.MaxAttempts = 3

	assert.Equal(t, queue.Outcome{Settlement: "retry", After: 2 * time.Second},
		queue.Decide(p, 2, queue.Result{Err: errBroken}))
	assert.Equal(t, queue.Outcome{Settlement: "dead_letter", DeadLetter: "exhausted"},
		queue.Decide(p, 3, queue.Result{Err: errBroken}))
	assert.Equal(t, queue.Outcome{Settlement: "dead_letter", DeadLetter: "exhausted"},
		queue.Decide(p, 3, queue.Result{Err: queue.Retry(time.Second)}), "a requested retry counts")

	p.OnExhausted = queue.OnExhaustedDrop

	assert.Equal(t, queue.Outcome{Settlement: "ack", Dropped: "exhausted"},
		queue.Decide(p, 3, queue.Result{Err: errBroken}))
}

// attemptOne starts an app whose handler on orders runs fn, pushes msg as attempt n and returns the delivery once it's
// settled, with the app's meter and logs.
func attemptOne(
	t *testing.T,
	s queue.Settings,
	msg queue.Message,
	n int,
	fn func(context.Context, order) error,
) (settled, meter, *recorder) {
	t.Helper()

	f := newFakeBackend()
	m := newMeter(t)
	logs := &recorder{}

	start(t, receiving(f, entry{}, queue.WithSettings(s), m.option(), logs.option(), handle("orders", fn)))

	d := newDelivery(msg, n)

	f.push("orders", d)

	got := d.wait(t)

	// The attempt's duration is recorded once it's settled and counted, so its counters and logs are complete then.
	require.Eventually(t, func() bool { return m.processed(t) == 1 }, 5*time.Second, time.Millisecond)

	return got, m, logs
}

func TestHandlerSuccessAcks(t *testing.T) {
	t.Parallel()

	got, _, _ := attemptOne(
		t,
		queue.Settings{},
		jsonMessage(t, "m1", order{ID: 1}),
		1,
		func(context.Context, order) error {
			return nil
		},
	)

	assert.Equal(t, settled{kind: "ack"}, got)
}

func TestHandlerPermanentFaultDeadLetters(t *testing.T) {
	t.Parallel()

	got, m, _ := attemptOne(
		t,
		queue.Settings{},
		jsonMessage(t, "m1", order{ID: 1}),
		1,
		func(context.Context, order) error {
			return fmt.Errorf("inserting: %w", &categorized{category: faults.Constraint})
		},
	)

	assert.Equal(t, "dead_letter", got.kind)
	assert.Contains(t, got.reason, "permanent")
	assert.Contains(t, got.reason, "constraint failure")
	assert.Equal(t, int64(1), m.sum(t, "queue.dead_lettered.messages", attribute.String("queue.reason", "permanent")))
}

func TestHandlerMissingDeadLettersAtOnce(t *testing.T) {
	t.Parallel()

	got, _, _ := attemptOne(
		t,
		queue.Settings{},
		jsonMessage(t, "m1", order{ID: 1}),
		1,
		func(context.Context, order) error {
			return &categorized{category: faults.Missing}
		},
	)

	assert.Equal(t, "dead_letter", got.kind)
}

func TestHandlerUnclassifiedAndUnknownRetry(t *testing.T) {
	t.Parallel()

	for name, err := range map[string]error{
		"unclassified":     errBroken,
		"explicit unknown": &categorized{category: faults.Unknown},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, m, _ := attemptOne(
				t,
				queue.Settings{},
				jsonMessage(t, "m1", order{}),
				1,
				func(context.Context, order) error {
					return err
				},
			)

			assert.Equal(t, settled{kind: "retry", after: queue.DefaultRetryDelay}, got)
			assert.Equal(t, int64(1), m.sum(t, "queue.retried.messages"))
		})
	}
}

func TestHandlerRequestedDeadLetter(t *testing.T) {
	t.Parallel()

	got, m, _ := attemptOne(t, queue.Settings{}, jsonMessage(t, "m1", order{}), 1, func(context.Context, order) error {
		return fmt.Errorf("bad order: %w", queue.ErrDeadLetter)
	})

	assert.Equal(t, "dead_letter", got.kind)
	assert.Equal(t, int64(1), m.sum(t, "queue.dead_lettered.messages", attribute.String("queue.reason", "requested")))
}

func TestHandlerRequestedDrop(t *testing.T) {
	t.Parallel()

	got, m, logs := attemptOne(
		t,
		queue.Settings{},
		jsonMessage(t, "m1", order{}),
		1,
		func(context.Context, order) error {
			return fmt.Errorf("stale: %w", queue.ErrDrop)
		},
	)

	assert.Equal(t, settled{kind: "ack"}, got)
	assert.Equal(t, int64(1), m.sum(t, "queue.dropped.messages", attribute.String("queue.reason", "requested")))
	assert.Equal(t, 1, logs.count("queue message dropped"))
}

func TestHandlerUndecodableBody(t *testing.T) {
	t.Parallel()

	for name, msg := range map[string]queue.Message{
		"wrong shape":   {ID: "m1", ContentType: "application/json", Body: []byte(`{"id":"x"}`)},
		"trailing data": {ID: "m1", ContentType: "application/json", Body: []byte(`{"id":1}{"id":2}`)},
		"no decoder":    {ID: "m1", ContentType: "application/x-protobuf", Body: []byte{1}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			called := false
			got, m, _ := attemptOne(t, queue.Settings{}, msg, 1, func(context.Context, order) error {
				called = true

				return nil
			})

			assert.Equal(t, "dead_letter", got.kind)
			assert.False(t, called)
			assert.Equal(t, int64(1),
				m.sum(t, "queue.dead_lettered.messages", attribute.String("queue.reason", "undecodable")))
		})
	}
}

func TestHandlerPanicIsRetried(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	logs := &recorder{}
	calls := make(chan int, 2)

	start(t, receiving(f, entry{}, logs.option(), handle("orders", func(_ context.Context, o order) error {
		calls <- o.ID

		if o.ID == 1 {
			panic("boom")
		}

		return nil
	})))

	first, second := newDelivery(
		jsonMessage(t, "m1", order{ID: 1}),
		1,
	), newDelivery(
		jsonMessage(t, "m2", order{ID: 2}),
		1,
	)

	f.push("orders", first)
	f.push("orders", second)

	assert.Equal(t, settled{kind: "retry", after: queue.DefaultRetryDelay}, first.wait(t))
	assert.Equal(t, settled{kind: "ack"}, second.wait(t), "the worker keeps handling other messages")
	require.Eventually(t, func() bool { return logs.count("queue message retried") == 1 }, 5*time.Second,
		time.Millisecond)

	stack, ok := logs.attr("queue handler panicked", "stack")

	require.True(t, ok)
	assert.Contains(t, stack, "panic")

	msg, _ := logs.attr("queue message retried", "error")

	assert.Contains(t, msg, "handler panicked: boom")
}

func TestHandlerBackoff(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	s := queue.Settings{RetryDelay: time.Second, RetryMaxDelay: 5 * time.Second}

	start(t, receiving(f, entry{}, queue.WithSettings(s),
		handle("orders", func(context.Context, order) error { return errBroken })))

	for n, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 5 * time.Second} {
		d := newDelivery(jsonMessage(t, "m1", order{}), n+1)

		f.push("orders", d)

		assert.Equal(t, settled{kind: "retry", after: want}, d.wait(t), "after attempt %d", n+1)
	}
}

func TestHandlerAsksForADelay(t *testing.T) {
	t.Parallel()

	got, m, _ := attemptOne(t, queue.Settings{}, jsonMessage(t, "m1", order{}), 1, func(context.Context, order) error {
		return queue.Retry(30 * time.Second)
	})

	assert.Equal(t, settled{kind: "retry", after: 30 * time.Second}, got)
	assert.Equal(t, int64(1), m.sum(t, "queue.retried.messages"))
	assert.Equal(t, uint64(1), m.processed(t, attribute.String("error.type", "retry")), "a stable error type")
}

func TestHandlerAttemptsRunOut(t *testing.T) {
	t.Parallel()

	s := queue.Settings{MaxAttempts: 3}
	got, m, logs := attemptOne(t, s, jsonMessage(t, "m1", order{}), 3, func(context.Context, order) error {
		return errBroken
	})

	assert.Equal(t, "dead_letter", got.kind)
	assert.Contains(t, got.reason, "exhausted")
	assert.Equal(t, int64(1), m.sum(t, "queue.dead_lettered.messages", attribute.String("queue.reason", "exhausted")))
	assert.Equal(t, 1, logs.count("queue message dead-lettered"))
}

func TestHandlerDropsWhenExhausted(t *testing.T) {
	t.Parallel()

	s := queue.Settings{MaxAttempts: 3, OnExhausted: queue.OnExhaustedDrop}
	got, m, logs := attemptOne(t, s, jsonMessage(t, "m1", order{}), 3, func(context.Context, order) error {
		return errBroken
	})

	assert.Equal(t, settled{kind: "ack"}, got)
	assert.Equal(t, int64(1), m.sum(t, "queue.dropped.messages", attribute.String("queue.reason", "exhausted")))
	assert.Equal(t, 1, logs.count("queue message dropped"))
}

func TestHandlerDeliveryFrom(t *testing.T) {
	t.Parallel()

	msg := jsonMessage(t, "order-42", order{ID: 42})
	msg.Metadata["tenant"] = "acme"

	var info queue.DeliveryInfo

	got, _, _ := attemptOne(t, queue.Settings{}, msg, 2, func(ctx context.Context, _ order) error {
		var ok bool

		info, ok = queue.DeliveryFrom(ctx)

		if !ok {
			return errBroken
		}

		return nil
	})

	assert.Equal(t, settled{kind: "ack"}, got)
	assert.Equal(t, queue.DeliveryInfo{
		ID:       "order-42",
		Broker:   "main",
		Queue:    "orders",
		Attempt:  2,
		Metadata: map[string]string{"tenant": "acme"},
	}, info)

	_, ok := queue.DeliveryFrom(t.Context())

	assert.False(t, ok)
}

func TestHandlerProtoMessageFromJSON(t *testing.T) {
	t.Parallel()

	f := newFakeBackend()
	got := make(chan string, 1)

	start(t, receiving(f, entry{}, handle("types", func(_ context.Context, m *typepb.Type) error {
		got <- m.GetName()

		return nil
	})))

	d := newDelivery(queue.Message{ID: "m1", ContentType: "application/json", Body: []byte(`{"name":"orders"}`)}, 1)

	f.push("types", d)

	assert.Equal(t, settled{kind: "ack"}, d.wait(t))
	assert.Equal(t, "orders", <-got)
}

func TestHandlerDuplicateQueue(t *testing.T) {
	t.Parallel()

	err := buildErr(t, on(newFakeBackend(), entry{}, handle("orders", noop), handle("orders", noop)))

	require.ErrorIs(t, err, queue.ErrDuplicateHandler)
	assert.ErrorContains(t, err, `queue "orders" on broker "main"`)
}

func TestHandlerDuplicateQueueFailsWithoutBuildingHandlers(t *testing.T) {
	t.Parallel()

	built := false
	constructor := func() func(context.Context, order) error {
		built = true

		return func(context.Context, order) error { return nil }
	}
	app := fx.New(fx.NopLogger, on(newFakeBackend(), entry{},
		queue.ProvideHandler[order]("main", "orders", constructor),
		queue.ProvideHandler[order]("main", "orders", constructor),
	))

	require.ErrorIs(t, app.Err(), queue.ErrDuplicateHandler)
	assert.False(t, built)
}

func TestHandlerInvalidQueue(t *testing.T) {
	t.Parallel()

	err := buildErr(t, on(newFakeBackend(), entry{}, handle("orders/eu", func(context.Context, order) error {
		return nil
	})))

	require.ErrorIs(t, err, queue.ErrInvalidQueue)
}

func TestNewWorkerChecksHandlers(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		handlers []queue.Handler
		want     error
		message  string
	}{
		"two on one queue": {
			[]queue.Handler{queue.NewHandler("main", "orders", noop), queue.NewHandler("main", "orders", noop)},
			queue.ErrDuplicateHandler, `queue "orders" on broker "main"`,
		},
		"an invalid queue": {
			[]queue.Handler{queue.NewHandler("main", "", noop)}, queue.ErrInvalidQueue, `""`,
		},
		"another broker's": {
			[]queue.Handler{queue.NewHandler("main", "orders", noop), queue.NewHandler("partner", "invoices", noop)},
			queue.ErrUndeclared, `the handler of queue "invoices" is on broker "partner", and the worker on "main"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := queue.NewWorker(queue.Settings{}, queue.WorkerParams{
				Broker:   "main",
				Backend:  named(newFakeBackend()),
				Handlers: tc.handlers,
			})

			require.ErrorIs(t, err, tc.want)
			assert.ErrorContains(t, err, tc.message)
		})
	}
}

func TestQueueNames(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"OrderEvents", "billing.invoices", "orders/eu", ""} {
		t.Run("refused "+name, func(t *testing.T) {
			t.Parallel()

			require.ErrorIs(
				t,
				buildErr(t, on(newFakeBackend(), entry{}, handle(name, noop))),
				queue.ErrInvalidQueue,
			)

			a := start(t, on(newFakeBackend(), entry{}))

			require.ErrorIs(t, a.Sender.Send(t.Context(), name, order{}), queue.ErrInvalidQueue)
		})
	}

	for _, name := range []string{"orders-created", "orders_v2", "0rders"} {
		t.Run("accepted "+name, func(t *testing.T) {
			t.Parallel()

			f := newFakeBackend()
			a := start(t, receiving(f, entry{}, handle(name, noop)))

			require.NoError(t, a.Sender.Send(t.Context(), name, order{}))
			assert.Contains(t, f.recorded(), "open-receiver:"+name)
		})
	}
}
