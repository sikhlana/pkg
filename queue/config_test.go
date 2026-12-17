package queue_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/queue"
)

func TestPolicyDefaults(t *testing.T) {
	t.Parallel()

	got := queue.Resolve(queue.Settings{}, queue.Policy{})

	assert.Equal(t, queue.Policy{
		HandlerTimeout: queue.DefaultHandlerTimeout,
		MaxAttempts:    queue.DefaultMaxAttempts,
		RetryDelay:     queue.DefaultRetryDelay,
		RetryMaxDelay:  queue.DefaultRetryMaxDelay,
		OnExhausted:    queue.OnExhaustedDeadLetter,
	}, got)
	assert.Equal(t, 30*time.Second, got.HandlerTimeout)
	assert.Equal(t, 5, got.MaxAttempts)
	assert.Equal(t, time.Second, got.RetryDelay)
	assert.Equal(t, 5*time.Minute, got.RetryMaxDelay)
	assert.Equal(t, 1, queue.Concurrency(queue.Config{}, "orders"))
	assert.Equal(t, 5*time.Second, queue.SettleTimeout)
}

func TestPolicySettingsWin(t *testing.T) {
	t.Parallel()

	global := queue.Policy{
		HandlerTimeout: time.Minute,
		MaxAttempts:    3,
		RetryDelay:     2 * time.Second,
		RetryMaxDelay:  time.Minute,
		OnExhausted:    queue.OnExhaustedDrop,
	}

	assert.Equal(t, global, queue.Resolve(queue.Settings{Policy: global}, queue.Policy{}))
}

func TestPolicyHandlersOwnWins(t *testing.T) {
	t.Parallel()

	own := queue.Policy{
		HandlerTimeout: 4 * time.Hour,
		MaxAttempts:    10,
		RetryDelay:     3 * time.Second,
		RetryMaxDelay:  time.Hour,
		OnExhausted:    queue.OnExhaustedDeadLetter,
	}
	s := queue.Settings{
		HandlerTimeout: 2 * time.Minute,
		MaxAttempts:    5,
		RetryDelay:     time.Second,
		RetryMaxDelay:  time.Minute,
		OnExhausted:    queue.OnExhaustedDrop,
	}

	assert.Equal(t, own, queue.Resolve(s, own))
	assert.Equal(t, 5, queue.Resolve(s, queue.Policy{}).MaxAttempts, "a handler without a policy keeps the global one")
}

func TestPolicyUnsetFieldsFallThrough(t *testing.T) {
	t.Parallel()

	got := queue.Resolve(queue.Settings{RetryDelay: 2 * time.Second}, queue.Policy{MaxAttempts: 10})

	assert.Equal(t, 10, got.MaxAttempts)
	assert.Equal(t, 2*time.Second, got.RetryDelay, "a field the handler's policy leaves unset comes from the settings")
	assert.Equal(t, queue.DefaultHandlerTimeout, got.HandlerTimeout, "a field neither sets is the default")
}

func TestPolicyHandlerTimeoutOrder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		settings queue.Settings
		own      queue.Policy
		want     time.Duration
	}{
		{name: "default", want: 30 * time.Second},
		{
			name:     "global",
			settings: queue.Settings{Policy: queue.Policy{HandlerTimeout: 2 * time.Minute}},
			want:     2 * time.Minute,
		},
		{
			name:     "the handler's over the global",
			settings: queue.Settings{Policy: queue.Policy{HandlerTimeout: 2 * time.Minute}},
			own:      queue.Policy{HandlerTimeout: 4 * time.Hour},
			want:     4 * time.Hour,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, queue.Resolve(tt.settings, tt.own).HandlerTimeout)
		})
	}
}

func TestConfigConcurrencyOrder(t *testing.T) {
	t.Parallel()

	cfg := queue.Config{Concurrency: 2, Queues: map[string]queue.Limits{"orders": {Concurrency: 4}}}

	assert.Equal(t, 4, queue.Concurrency(cfg, "orders"), "the queue's entry")
	assert.Equal(t, 2, queue.Concurrency(cfg, "invoices"), "the global key")
	assert.Equal(t, queue.DefaultConcurrency, queue.Concurrency(queue.Config{}, "orders"), "the default")
}

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cfg  queue.Config
		key  string
	}{
		{name: "negative concurrency", cfg: queue.Config{Concurrency: -1}, key: "concurrency"},
		{
			name: "negative concurrency in a queue entry",
			cfg:  queue.Config{Queues: map[string]queue.Limits{"orders": {Concurrency: -1}}},
			key:  "queues.orders.concurrency",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := configvalidator.Validate(&tt.cfg)

			require.Error(t, err)

			e, ok := errors.AsType[*configvalidator.Error](err)

			require.True(t, ok)
			assert.Equal(t, tt.key, e.Key)
		})
	}

	require.NoError(t, configvalidator.Validate(&queue.Config{}), "mode may be unset")
	require.NoError(t, configvalidator.Validate(&queue.Config{
		Mode:        "local",
		Concurrency: 2,
		Queues:      map[string]queue.Limits{"orders": {Concurrency: 4}},
	}))
}

func TestPolicyIsNotOperatorConfig(t *testing.T) {
	t.Parallel()

	keys := configKeys(reflect.TypeFor[queue.Config](), "")

	assert.ElementsMatch(t, []string{"mode", "concurrency", "queues"}, keys)
	assert.ElementsMatch(t, []string{"concurrency"}, configKeys(reflect.TypeFor[queue.Limits](), ""),
		"a queue's entry holds only its concurrency")
}
