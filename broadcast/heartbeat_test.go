package broadcast_test

import (
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
)

// interval and timeout pace heartbeat tests, whose clock only moves when the test moves it.
const (
	interval = time.Second
	timeout  = 3 * time.Second
)

// clock is a test's monotonic clock and heartbeat ticker.
type clock struct {
	mu    sync.Mutex
	now   time.Duration
	ticks chan time.Time
}

// newClock returns a clock at zero.
func newClock() *clock {
	return &clock{ticks: make(chan time.Time)}
}

// elapsed returns the clock's reading.
func (c *clock) elapsed() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

// advance moves the clock on by d.
func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now += d
}

// tick moves the clock on an interval and fires the heartbeat ticker, returning once the heartbeat loop has taken it.
func (c *clock) tick(t *testing.T) {
	t.Helper()

	c.advance(interval)

	select {
	case c.ticks <- time.Time{}:
	case <-time.After(5 * time.Second):
		require.Fail(t, "the heartbeat loop never took the tick")
	}
}

// heartbeating builds an app of opts with a heartbeat on c's clock, runs it, and waits for its receiver to serve.
func heartbeating(t *testing.T, c *clock, h *hub, cfg broadcast.Config, opts ...fx.Option) replica {
	t.Helper()

	cfg.HeartbeatInterval, cfg.HeartbeatTimeout = interval, timeout
	a := build(t, receiving(h, cfg, opts...))

	broadcast.SetClock(a.Receiver, c.elapsed, c.ticks)
	a.run()

	check := a.Receiver.Check()

	require.Eventually(t, func() bool { return check(t.Context()) == nil }, 5*time.Second, time.Millisecond)

	if cfg.Mode != "local" {
		require.Eventually(t, func() bool { return h.heartbeats(t) > 0 }, 5*time.Second, time.Millisecond,
			"the first heartbeat is sent, and delivered unless the hub is silent, before the test moves the clock")
	}

	return a.replica
}

func TestHeartbeatCheckPassesOnAHealthyTransport(t *testing.T) {
	t.Parallel()

	c := newClock()
	r := heartbeating(t, c, &hub{}, broadcast.Config{})
	check := r.Receiver.HeartbeatCheck()

	require.NoError(t, check(t.Context()))

	for range 10 {
		c.tick(t)
	}

	require.NoError(t, check(t.Context()), "heartbeats keep arriving")
}

func TestHeartbeatCheckFailsWhenTheTransportStops(t *testing.T) {
	t.Parallel()

	c := newClock()
	h := &hub{}
	logs := &recorder{}
	m := newMeter(t)
	r := heartbeating(t, c, h, broadcast.Config{}, fx.Supply(slog.New(logs)), m.option())
	check := r.Receiver.HeartbeatCheck()

	require.NoError(t, check(t.Context()))

	h.silent.Store(true)

	for range 5 {
		c.tick(t)
	}

	require.ErrorIs(t, check(t.Context()), broadcast.ErrNoHeartbeat)
	require.Eventually(t, func() bool {
		return m.sum(t, "broadcast.heartbeat.missed") >= 1
	}, 5*time.Second, time.Millisecond)
	assert.GreaterOrEqual(t, logs.warnings("broadcast heartbeats missed"), 1)

	h.silent.Store(false)
	c.tick(t)

	require.Eventually(t, func() bool { return check(t.Context()) == nil }, 5*time.Second, time.Millisecond)
}

func TestHeartbeatCheckFailsWhenNothingIsEverDelivered(t *testing.T) {
	t.Parallel()

	c := newClock()
	h := &hub{}

	h.silent.Store(true)

	r := heartbeating(t, c, h, broadcast.Config{})
	check := r.Receiver.HeartbeatCheck()

	require.NoError(t, check(t.Context()), "the clock starts when serving does")

	c.advance(timeout + time.Nanosecond)

	require.ErrorIs(t, check(t.Context()), broadcast.ErrNoHeartbeat)
	require.Positive(t, h.heartbeats(t), "heartbeats are published")
}

func TestHeartbeatAgeComesFromTheMonotonicClock(t *testing.T) {
	t.Parallel()

	c := newClock()
	h := &hub{}

	h.silent.Store(true)

	r := heartbeating(t, c, h, broadcast.Config{})
	check := r.Receiver.HeartbeatCheck()

	// The check reads only the monotonic clock: however far the wall clock steps, the age is the time the monotonic
	// clock has moved.
	c.advance(timeout)
	require.NoError(t, check(t.Context()), "exactly the timeout old")

	c.advance(time.Nanosecond)
	require.ErrorIs(t, check(t.Context()), broadcast.ErrNoHeartbeat)
}

func TestHeartbeatCheckPassesUnderTheLocalConnector(t *testing.T) {
	t.Parallel()

	c := newClock()
	r := heartbeating(t, c, &hub{}, broadcast.Config{Mode: "local"})

	c.advance(10 * timeout)
	require.NoError(t, r.Receiver.HeartbeatCheck()(t.Context()))
}

func TestHeartbeatCheckFailsWhileNotServing(t *testing.T) {
	t.Parallel()

	r := start(t, on(&hub{}, broadcast.Config{}))

	require.ErrorIs(t, r.Receiver.HeartbeatCheck()(t.Context()), broadcast.ErrNotServing)
}

func TestHeartbeatTimeoutNotLongerThanTheInterval(t *testing.T) {
	t.Parallel()

	for name, cfg := range map[string]broadcast.Config{
		"equal":         {HeartbeatInterval: time.Second, HeartbeatTimeout: time.Second},
		"shorter":       {HeartbeatInterval: time.Second, HeartbeatTimeout: time.Millisecond},
		"default below": {HeartbeatTimeout: 5 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := broadcast.NewReceiver(broadcast.ReceiverParams{Config: cfg, Connector: (&hub{}).connector()})

			require.ErrorIs(t, err, broadcast.ErrHeartbeatTimeout)
		})
	}
}

// The spec's "not in readiness by default" is approximated here: broadcast can't import httphealth (see design.md's
// review-fix record), so what the core promises is that a failing heartbeat fails only HeartbeatCheck, leaving the
// receiver's own check passing and the app running.
func TestNotInReadinessByDefaultFailingHeartbeatFailsOnlyItsOwnCheck(t *testing.T) {
	t.Parallel()

	c := newClock()
	h := &hub{}
	r := heartbeating(t, c, h, broadcast.Config{})

	h.silent.Store(true)
	c.advance(timeout + time.Nanosecond)

	require.ErrorIs(t, r.Receiver.HeartbeatCheck()(t.Context()), broadcast.ErrNoHeartbeat)
	require.NoError(t, r.Receiver.Check()(t.Context()), "the receiver still serves")
	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"), "the app still broadcasts")
}
