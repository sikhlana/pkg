package amqpqueue_test

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/amqp/amqpqueue"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/queue"
)

func TestDefaultRetryTiers(t *testing.T) {
	t.Parallel()

	tiers := amqpqueue.DefaultRetryTiers()

	require.Len(t, tiers, 10)
	assert.Equal(t, time.Second, tiers[0])
	assert.Equal(t, 512*time.Second, tiers[9])
	assert.GreaterOrEqual(t, tiers[9], queue.DefaultRetryMaxDelay, "the default tiers cover the core's default cap")
}

func TestTierChoice(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ delay, want time.Duration }{
		{delay: time.Millisecond, want: time.Second},
		{delay: time.Second, want: time.Second},
		{delay: 3 * time.Second, want: 4 * time.Second},
		{delay: queue.DefaultRetryMaxDelay, want: 512 * time.Second},
		{delay: time.Hour, want: 512 * time.Second},
	} {
		assert.Equal(t, tc.want, amqpqueue.Tier(amqpqueue.Config{}, tc.delay), "delay %s", tc.delay)
	}

	assert.Equal(
		t,
		5*time.Second,
		amqpqueue.Tier(amqpqueue.Config{RetryTiers: []time.Duration{5 * time.Second, time.Second}}, 2*time.Second),
		"configured tiers are sorted",
	)
}

// keys returns the config key of every *configvalidator.Error joined in err.
func keys(err error) []string {
	var got []string

	for _, e := range leaves(err) {
		got = append(got, e.Key)
	}

	return got
}

// leaves returns every *configvalidator.Error in err's tree.
func leaves(err error) []*configvalidator.Error {
	if e, ok := err.(*configvalidator.Error); ok { //nolint:errorlint // A leaf is matched exactly; the tree is walked below.
		return []*configvalidator.Error{e}
	}

	var out []*configvalidator.Error

	switch u := err.(type) { //nolint:errorlint // Unwrapping one level at a time is the walk.
	case interface{ Unwrap() []error }:
		for _, child := range u.Unwrap() {
			out = append(out, leaves(child)...)
		}
	case interface{ Unwrap() error }:
		out = append(out, leaves(u.Unwrap())...)
	}

	return out
}

func TestInvalidSectionIsReportedUnderAMQP(t *testing.T) {
	t.Parallel()

	backend := amqpqueue.New(amqpqueue.Params{
		Config:   amqpqueue.Config{RetryTiers: []time.Duration{time.Second, 0, 1500 * time.Millisecond}},
		Provider: amqpclient.NewProvider(amqpclient.ProviderParams{}),
	})

	_, err := backend.OpenSender(t.Context())

	require.Error(t, err)
	require.ErrorIs(t, err, amqpqueue.ErrInvalidRetryTier)
	assert.ElementsMatch(
		t,
		[]string{"amqp.client.addrs", "amqp.client.user", "amqp.retry_tiers[1]", "amqp.retry_tiers[2]"},
		keys(err),
	)
}

func TestInvalidSectionFailsStartup(t *testing.T) {
	t.Parallel()

	app := fx.New(fx.NopLogger,
		queue.Module,
		fx.Supply(queue.Config{Mode: "amqp"}, amqpqueue.Config{}),
		amqpclient.Module,
		amqpqueue.Module,
		fx.Invoke(func(queue.Sender) {}),
	)

	require.NoError(t, app.Err())

	err := app.Start(t.Context())

	require.Error(t, err)
	assert.Contains(t, keys(err), "amqp.client.addrs")
}

func TestUnselectedBackendMakesNoConnection(t *testing.T) {
	t.Parallel()

	var builds atomic.Int32

	app := fx.New(fx.NopLogger,
		queue.Module,
		queue.ProvideRunner(),
		fx.Supply(queue.Config{Mode: "local"}, amqpqueue.Config{}, counting(&builds)),
		amqpqueue.Module,
		fx.Invoke(func(queue.Sender) {}),
	)

	require.NoError(t, app.Err())
	require.NoError(t, app.Start(t.Context()))
	require.NoError(t, app.Stop(t.Context()))
	assert.Zero(t, builds.Load(), "an empty, unselected section is never validated or connected")
}
