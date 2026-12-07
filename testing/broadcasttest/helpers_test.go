package broadcasttest_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/testing/broadcasttest"
)

// replica is a started test app on a hub.
type replica struct {
	Sender   broadcast.Sender
	Receiver *broadcast.Receiver
}

// runnersParams collects a test app's kernelrun runners.
type runnersParams struct {
	fx.In

	Runners []kernelrun.Runner `group:"kernelrun:runner"`
}

// start builds and starts an app on hub that receives, with opts, runs its runner, waits for it to serve, and stops it
// all when the test ends.
func start(t *testing.T, hub *broadcasttest.Hub, opts ...fx.Option) replica {
	t.Helper()

	var (
		r       replica
		runners []kernelrun.Runner
	)

	app := fxtest.New(t,
		fx.NopLogger,
		broadcast.Module,
		broadcast.ProvideRunner(),
		fx.Supply(broadcast.Config{Mode: "memory"}),
		broadcast.ProvideConnector("memory", hub.Connector),
		fx.Options(opts...),
		fx.Populate(&r.Sender, &r.Receiver),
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

	check := r.Receiver.Check()

	require.Eventually(t, func() bool { return check(t.Context()) == nil }, 5*time.Second, time.Millisecond)

	return r
}

// collector records what a subscriber was called with.
type collector struct {
	mu  sync.Mutex
	got []string
}

// subscribe registers c as a subscriber of cache.evict.
func (c *collector) subscribe() fx.Option {
	return broadcast.ProvideSubscriber[string]("cache.evict", func() func(context.Context, string) error {
		return func(_ context.Context, v string) error {
			c.mu.Lock()
			defer c.mu.Unlock()

			c.got = append(c.got, v)

			return nil
		}
	})
}

// values returns what the subscriber was called with so far.
func (c *collector) values() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.got)
}

// waitFor waits until the collector holds n values and returns them.
func (c *collector) waitFor(t *testing.T, n int) []string {
	t.Helper()

	require.Eventually(t, func() bool { return len(c.values()) >= n }, 5*time.Second, time.Millisecond)

	return c.values()
}
