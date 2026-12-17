package amqpqueue_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/amqp/amqpqueue"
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
		assert.Equal(t, tc.want, amqpqueue.Tier(amqpqueue.Settings{}, tc.delay), "delay %s", tc.delay)
	}

	assert.Equal(
		t,
		5*time.Second,
		amqpqueue.Tier(amqpqueue.Settings{RetryTiers: []time.Duration{5 * time.Second, time.Second}}, 2*time.Second),
		"the settings' tiers are sorted",
	)
}

func TestNewRefusesInvalidRetryTiers(t *testing.T) {
	t.Parallel()

	_, err := amqpqueue.New(
		amqpqueue.Settings{RetryTiers: []time.Duration{time.Second, 0, 1500 * time.Millisecond}},
		amqpqueue.Params{Provider: amqpclient.NewProvider(amqpclient.ProviderParams{})},
	)

	require.ErrorIs(t, err, amqpqueue.ErrInvalidRetryTier)
	assert.ElementsMatch(t, []string{"Settings.RetryTiers[1]", "Settings.RetryTiers[2]"}, keys(err))
}

func TestModuleTakesItsSettings(t *testing.T) {
	t.Parallel()

	tests := map[string]fx.Option{
		"WithSettings": amqpqueue.WithSettings(amqpqueue.Settings{RetryTiers: []time.Duration{-time.Second}}),
		"AsSettings": fx.Provide(amqpqueue.AsSettings(func() amqpqueue.Settings {
			return amqpqueue.Settings{RetryTiers: []time.Duration{-time.Second}}
		})),
	}

	for name, settings := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := fx.New(fx.NopLogger,
				queue.Module,
				fx.Supply(queue.Config{Mode: "amqp"}, amqpqueue.Config{}),
				amqpclient.Module,
				amqpqueue.Module,
				settings,
				fx.Invoke(func(queue.Sender) {}),
			)

			require.ErrorIs(t, app.Err(), amqpqueue.ErrInvalidRetryTier)
			assert.Contains(t, app.Err().Error(), "Settings.RetryTiers[0]")
		})
	}
}
