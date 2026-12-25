package broadcast_test

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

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

	settings := broadcast.WithSettings(broadcast.Settings{HeartbeatInterval: interval, HeartbeatTimeout: timeout})
	a := build(t, receiving(h, cfg, append([]fx.Option{settings}, opts...)...))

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

// hangingMode is the name tests register a hangingBackend under.
const hangingMode = "hanging"

// hangingBackend is a hub's backend whose sends, while hang is set, don't return until their context ends. They hang
// before delivering, or once they have when delivers is set.
type hangingBackend struct {
	broadcast.Backend

	hang     atomic.Bool
	delivers bool
}

// OpenPublisher returns the hub's publish half, hanging as b says.
func (b *hangingBackend) OpenPublisher(ctx context.Context) (broadcast.Publisher, error) {
	pub, err := b.Backend.OpenPublisher(ctx)
	if err != nil {
		return nil, err
	}

	return hangingPub{Publisher: pub, b: b}, nil
}

// hangingPub is a hangingBackend's publish half.
type hangingPub struct {
	broadcast.Publisher

	b *hangingBackend
}

// Publish sends frame through the hub, unless the backend hangs before delivering, then hangs if the backend does.
func (p hangingPub) Publish(ctx context.Context, topic string, frame []byte) error {
	hang := p.b.hang.Load()

	if !hang || p.b.delivers {
		if err := p.Publisher.Publish(ctx, topic, frame); err != nil {
			return err
		}
	}

	if !hang {
		return nil
	}

	<-ctx.Done()

	return ctx.Err()
}

// onHanging runs an app of opts over b, at the default settings, in the test's synctest bubble. It returns halfway
// between the first heartbeat and the next, so a test that sleeps whole intervals never wakes on a tick.
func onHanging(t *testing.T, b *hangingBackend, opts ...fx.Option) replica {
	t.Helper()

	h := &hub{}
	b.Backend = h.backend()

	a := build(t, receiving(h, broadcast.Config{Mode: hangingMode}, append([]fx.Option{
		broadcast.ProvideBackend(hangingMode, func() broadcast.Backend { return b }),
	}, opts...)...))

	a.run()
	time.Sleep(broadcast.DefaultHeartbeatInterval / 2)

	return a.replica
}

func TestHangingSendsAreReportedAsAnOutage(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		b := &hangingBackend{}
		logs := &recorder{}
		m := newMeter(t)

		onHanging(t, b, fx.Supply(slog.New(logs)), m.option())
		b.hang.Store(true)
		time.Sleep(2 * time.Minute)

		assert.Equal(t, 1, logs.warnings("broadcast heartbeats missed"), "an outage logs once")
		assert.Equal(t, int64(9), m.sum(t, "broadcast.heartbeat.missed"),
			"the last heartbeat arrived at 0s, so each interval from 40s to 120s is past the timeout")
	})
}

func TestHeartbeatsGoOutAgainOnceSendsStopHanging(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		b := &hangingBackend{}
		check := onHanging(t, b).Receiver.HeartbeatCheck()

		b.hang.Store(true)
		time.Sleep(2 * time.Minute)
		require.ErrorIs(t, check(t.Context()), broadcast.ErrNoHeartbeat)

		b.hang.Store(false)
		time.Sleep(broadcast.DefaultHeartbeatInterval)
		require.NoError(t, check(t.Context()), "a heartbeat went out within an interval")
	})
}

func TestHeartbeatsDeliveredBySendsThatHangCount(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		b := &hangingBackend{delivers: true}
		logs := &recorder{}
		m := newMeter(t)

		b.hang.Store(true)

		check := onHanging(t, b, fx.Supply(slog.New(logs)), m.option()).Receiver.HeartbeatCheck()

		for range 2 * time.Minute / broadcast.DefaultHeartbeatInterval {
			time.Sleep(broadcast.DefaultHeartbeatInterval)
			require.NoError(t, check(t.Context()), "each heartbeat arrived, though its send never finished")
		}

		assert.Zero(t, logs.warnings("broadcast heartbeats missed"))
		assert.Zero(t, m.sum(t, "broadcast.heartbeat.missed"))
	})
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

func TestHeartbeatCheckPassesUnderTheLocalBackend(t *testing.T) {
	t.Parallel()

	c := newClock()
	r := heartbeating(t, c, &hub{}, broadcast.Config{Mode: "local"})

	c.advance(10 * timeout)
	require.NoError(t, r.Receiver.HeartbeatCheck()(t.Context()))
}

func TestHeartbeatCheckPassesOnAHandBuiltLocalReceiverWithNoMode(t *testing.T) {
	t.Parallel()

	receiver, err := broadcast.NewReceiver(
		broadcast.Settings{HeartbeatInterval: interval, HeartbeatTimeout: timeout},
		broadcast.ReceiverParams{
			Config:  broadcast.Config{},
			Backend: broadcast.Local{},
			Subscribers: []broadcast.Subscriber{
				broadcast.NewSubscriber("cache.evict", func(context.Context, string) error { return nil }),
			},
		},
	)
	require.NoError(t, err)

	c := newClock()
	broadcast.SetClock(receiver, c.elapsed, c.ticks)

	lc := fxtest.NewLifecycle(t)
	lc.Append(fx.Hook{OnStart: receiver.Start, OnStop: receiver.Stop})
	lc.RequireStart()

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- receiver.Serve(ctx) }()

	check := receiver.Check()

	require.Eventually(t, func() bool { return check(t.Context()) == nil }, 5*time.Second, time.Millisecond)

	c.advance(10 * timeout)
	require.NoError(t, receiver.HeartbeatCheck()(t.Context()), "the local backend needs no heartbeat")

	cancel()
	require.NoError(t, <-done)
	lc.RequireStop()
}

// wrappedLocal is the local backend behind a wrapper, as an app instrumenting its backends registers it.
type wrappedLocal struct {
	broadcast.Local
}

func TestHeartbeatCheckPassesOnAWrappedLocalRegisteredAsLocal(t *testing.T) {
	t.Parallel()

	a := build(t,
		broadcast.Module,
		broadcast.ProvideRunner(),
		fx.Supply(broadcast.Config{}),
		broadcast.ProvideBackend("local", func() broadcast.Backend { return wrappedLocal{} }),
		broadcast.WithSettings(broadcast.Settings{HeartbeatInterval: interval, HeartbeatTimeout: timeout}),
		ignoring("cache.evict"),
	)

	c := newClock()
	broadcast.SetClock(a.Receiver, c.elapsed, c.ticks)
	a.run()

	check := a.Receiver.Check()

	require.Eventually(t, func() bool { return check(t.Context()) == nil }, 5*time.Second, time.Millisecond)

	c.advance(10 * timeout)
	require.NoError(t, a.Receiver.HeartbeatCheck()(t.Context()), "the mode local needs no heartbeat")
}

func TestHeartbeatCheckFailsWhileNotServing(t *testing.T) {
	t.Parallel()

	r := start(t, on(&hub{}, broadcast.Config{}))

	require.ErrorIs(t, r.Receiver.HeartbeatCheck()(t.Context()), broadcast.ErrNotServing)
}

func TestHeartbeatTimeoutNotLongerThanTheInterval(t *testing.T) {
	t.Parallel()

	for name, s := range map[string]broadcast.Settings{
		"equal":         {HeartbeatInterval: time.Second, HeartbeatTimeout: time.Second},
		"shorter":       {HeartbeatInterval: time.Second, HeartbeatTimeout: time.Millisecond},
		"default below": {HeartbeatTimeout: 5 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := broadcast.NewReceiver(s, broadcast.ReceiverParams{Backend: (&hub{}).backend()})

			require.ErrorIs(t, err, broadcast.ErrHeartbeatTimeout)
			assert.Contains(t, err.Error(), "Settings.HeartbeatTimeout")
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
	r := heartbeating(t, c, h, broadcast.Config{}, ignoring("cache.evict"))

	h.silent.Store(true)
	c.advance(timeout + time.Nanosecond)

	require.ErrorIs(t, r.Receiver.HeartbeatCheck()(t.Context()), broadcast.ErrNoHeartbeat)
	require.NoError(t, r.Receiver.Check()(t.Context()), "the receiver still serves")
	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"), "the app still broadcasts")
}
