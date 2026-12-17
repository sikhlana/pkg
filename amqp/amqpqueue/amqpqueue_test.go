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

	service(t, b.config(), handleOrders(func(ctx context.Context, o order) error {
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

	sender := service(t, b.config(), queue.DeclareQueue("orders"))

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

func TestClusterLosingTheConnectedNode(t *testing.T) {
	t.Parallel()

	nodes := startCluster(t)
	nodes[0].provision(t, "orders")
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		node, err := nodes[0].leader(t.Context(), "orders")

		if assert.NoError(c, err) {
			assert.Equal(c, "rabbit@node1", node)
		}
	}, eventually, 100*time.Millisecond, "node1, where the queue was declared, leads it")

	cfg := clusterConfig(nodes)

	var (
		mu        sync.Mutex
		handled   = map[int]int{}
		confirmed []int
	)

	service(t, cfg, handleOrders(func(_ context.Context, o order) error {
		mu.Lock()
		defer mu.Unlock()

		handled[o.ID]++

		return nil
	}))

	sender := service(t, cfg, queue.DeclareQueue("orders"))

	ctx, cancel := context.WithCancel(t.Context())

	var wg sync.WaitGroup

	// Stop sending before the services stop, even when an assertion below fails the test early.
	defer func() {
		cancel()
		wg.Wait()
	}()

	// Keep sending, recording every send the broker confirmed; a send failing while the cluster fails over is left out.
	wg.Go(func() {
		for id := 1; ctx.Err() == nil; id++ {
			sendCtx, sendCancel := context.WithTimeout(ctx, 5*time.Second)
			err := sender.Send(sendCtx, "orders", order{ID: id, Kind: "ok"})

			sendCancel()

			if err == nil {
				mu.Lock()

				confirmed = append(confirmed, id)
				mu.Unlock()
			}

			time.Sleep(10 * time.Millisecond)
		}
	})

	counts := func() (int, int) {
		mu.Lock()
		defer mu.Unlock()

		return len(confirmed), len(handled)
	}

	require.Eventually(t, func() bool { _, h := counts(); return h >= 20 }, eventually, 10*time.Millisecond,
		"handling under way through node1")

	// node1 holds both services' connections and leads the queue: killing it, with no grace period for an orderly
	// shutdown or a leadership handover, moves the connections to node2 and the leadership to another member at once.
	kill := time.Duration(0)

	require.NoError(t, nodes[0].ctr.Stop(t.Context(), &kill))

	state, err := nodes[0].ctr.State(t.Context())
	require.NoError(t, err)
	require.Equal(t, 137, state.ExitCode, "node1 was killed, not shut down in order")

	sentAtStop, handledAtStop := counts()

	require.Eventually(t, func() bool { c, _ := counts(); return c >= sentAtStop+20 }, eventually, 10*time.Millisecond,
		"sends resume through another node")
	require.Eventually(t, func() bool { _, h := counts(); return h >= handledAtStop+20 }, eventually,
		10*time.Millisecond, "handling continues through another node")

	cancel()
	wg.Wait()

	// Every confirmed send is handled at least once: the quorum queue committed it on a majority before confirming.
	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()

		for _, id := range confirmed {
			if handled[id] == 0 {
				return false
			}
		}

		return true
	}, eventually, 10*time.Millisecond, "a confirmed send was lost")
}

// handleOrders registers fn as the handler of the orders queue.
func handleOrders(fn func(context.Context, order) error) fx.Option {
	return queue.ProvideHandler[order]("orders", func() func(context.Context, order) error { return fn })
}
