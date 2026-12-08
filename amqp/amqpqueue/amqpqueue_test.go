package amqpqueue_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/queue"
)

// order is the value the end-to-end test sends.
type order struct {
	ID   int    `json:"id"`
	Kind string `json:"kind"`
}

// errFlaky is the transient failure the handler returns on a flaky order's first attempt.
var errFlaky = errors.New("flaky upstream")

// constraint is a failure faults classifies as permanent.
type constraint struct{}

// Error names the failure.
func (constraint) Error() string {
	return "order already exists"
}

// Category returns faults.Constraint.
func (constraint) Category() faults.Category {
	return faults.Constraint
}

func TestTwoServicesOnOneBroker(t *testing.T) {
	t.Parallel()

	b := startBroker(t)
	b.provision(t, "orders")

	var (
		mu       sync.Mutex
		attempts = map[int][]int{}
		done     = make(chan int, 4)
	)

	service(t, "amqp", b.config(), handleOrders(func(ctx context.Context, o order) error {
		info, _ := queue.DeliveryFrom(ctx)

		mu.Lock()

		attempts[o.ID] = append(attempts[o.ID], info.Attempt)
		mu.Unlock()

		switch {
		case o.Kind == "permanent":
			return constraint{}
		case o.Kind == "flaky" && info.Attempt == 1:
			return errFlaky
		default:
			done <- o.ID

			return nil
		}
	}))

	sender := service(t, "amqp", b.config())

	require.NoError(t, sender.Send(t.Context(), "orders", order{ID: 1, Kind: "flaky"}))
	require.NoError(t, sender.Send(t.Context(), "orders", order{ID: 2, Kind: "permanent"}))

	select {
	case id := <-done:
		assert.Equal(t, 1, id)
	case <-time.After(eventually):
		require.FailNow(t, "the flaky order was never handled")
	}

	ch := b.raw(t)
	dead := b.get(t, ch, "orders.dlq")

	assert.JSONEq(t, `{"id":2,"kind":"permanent"}`, string(dead.Body))
	assert.Contains(t, dead.Headers["x-dead-letter-reason"], "permanent")

	mu.Lock()
	defer mu.Unlock()

	assert.Equal(t, []int{1, 2}, attempts[1], "retried once after the transient failure")
	assert.Equal(t, []int{1}, attempts[2], "dead-lettered on its first attempt")
}

// handleOrders registers fn as the handler of the orders queue.
func handleOrders(fn func(context.Context, order) error) fx.Option {
	return queue.ProvideHandler[order]("orders", func() func(context.Context, order) error { return fn })
}
