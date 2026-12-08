package queue_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/queue"
)

func TestConfigDefaults(t *testing.T) {
	t.Parallel()

	got := queue.Resolve(queue.Config{Mode: "local"}, "orders", 0)

	assert.Equal(t, queue.Policy{
		HandlerTimeout: queue.DefaultHandlerTimeout,
		Concurrency:    queue.DefaultConcurrency,
		MaxAttempts:    queue.DefaultMaxAttempts,
		RetryDelay:     queue.DefaultRetryDelay,
		RetryMaxDelay:  queue.DefaultRetryMaxDelay,
		OnExhausted:    "dead_letter",
	}, got)
	assert.Equal(t, 30*time.Second, got.HandlerTimeout)
	assert.Equal(t, 1, got.Concurrency)
	assert.Equal(t, 5, got.MaxAttempts)
	assert.Equal(t, time.Second, got.RetryDelay)
	assert.Equal(t, 5*time.Minute, got.RetryMaxDelay)
	assert.Equal(t, 5*time.Second, queue.SettleTimeout)
}

func TestConfigGlobalPolicyWins(t *testing.T) {
	t.Parallel()

	global := queue.Policy{
		HandlerTimeout: time.Minute,
		Concurrency:    2,
		MaxAttempts:    3,
		RetryDelay:     2 * time.Second,
		RetryMaxDelay:  time.Minute,
		OnExhausted:    "drop",
	}

	assert.Equal(t, global, queue.Resolve(queue.Config{Mode: "local", Policy: global}, "orders", 0))
}

func TestConfigQueueEntryWins(t *testing.T) {
	t.Parallel()

	entry := queue.Policy{
		HandlerTimeout: 6 * time.Hour,
		Concurrency:    4,
		MaxAttempts:    10,
		RetryDelay:     3 * time.Second,
		RetryMaxDelay:  time.Hour,
		OnExhausted:    "dead_letter",
	}
	cfg := queue.Config{
		Mode:           "local",
		HandlerTimeout: time.Minute,
		Concurrency:    2,
		MaxAttempts:    5,
		RetryDelay:     time.Second,
		RetryMaxDelay:  time.Minute,
		OnExhausted:    "drop",
		Queues:         map[string]queue.Policy{"orders": entry},
	}

	assert.Equal(t, entry, queue.Resolve(cfg, "orders", 4*time.Hour))
	assert.Equal(t, 5, queue.Resolve(cfg, "invoices", 0).MaxAttempts, "another queue keeps the global policy")
}

func TestConfigUnsetEntryFieldsFallThrough(t *testing.T) {
	t.Parallel()

	cfg := queue.Config{
		Mode:        "local",
		MaxAttempts: 5,
		Queues:      map[string]queue.Policy{"orders": {Concurrency: 4}},
	}
	got := queue.Resolve(cfg, "orders", 0)

	assert.Equal(t, 4, got.Concurrency)
	assert.Equal(t, 5, got.MaxAttempts)
	assert.Equal(t, queue.DefaultRetryDelay, got.RetryDelay)
}

func TestConfigHandlerTimeoutOrder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		cfg     queue.Config
		timeout time.Duration
		want    time.Duration
	}{
		{name: "default", want: queue.DefaultHandlerTimeout},
		{name: "global", cfg: queue.Config{Policy: queue.Policy{HandlerTimeout: time.Minute}}, want: time.Minute},
		{
			name:    "the handler's over the global",
			cfg:     queue.Config{Policy: queue.Policy{HandlerTimeout: time.Minute}},
			timeout: 4 * time.Hour,
			want:    4 * time.Hour,
		},
		{
			name: "the queue's entry over the handler's",
			cfg: queue.Config{
				Policy: queue.Policy{HandlerTimeout: time.Minute},
				Queues: map[string]queue.Policy{"renders": {HandlerTimeout: 6 * time.Hour}},
			},
			timeout: 4 * time.Hour,
			want:    6 * time.Hour,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, queue.Resolve(tt.cfg, "renders", tt.timeout).HandlerTimeout)
		})
	}
}

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cfg  queue.Config
		key  string
	}{
		{name: "mode unset", cfg: queue.Config{}, key: "mode"},
		{
			name: "negative handler_timeout",
			cfg:  queue.Config{Mode: "local", Policy: queue.Policy{HandlerTimeout: -time.Second}},
			key:  "handler_timeout",
		},
		{
			name: "negative concurrency",
			cfg:  queue.Config{Mode: "local", Policy: queue.Policy{Concurrency: -1}},
			key:  "concurrency",
		},
		{
			name: "negative max_attempts",
			cfg:  queue.Config{Mode: "local", Policy: queue.Policy{MaxAttempts: -1}},
			key:  "max_attempts",
		},
		{
			name: "negative retry_delay",
			cfg:  queue.Config{Mode: "local", Policy: queue.Policy{RetryDelay: -time.Second}},
			key:  "retry_delay",
		},
		{
			name: "negative retry_max_delay",
			cfg:  queue.Config{Mode: "local", Policy: queue.Policy{RetryMaxDelay: -time.Second}},
			key:  "retry_max_delay",
		},
		{
			name: "unknown on_exhausted",
			cfg:  queue.Config{Mode: "local", Policy: queue.Policy{OnExhausted: "requeue"}},
			key:  "on_exhausted",
		},
		{
			name: "negative max_attempts in a queue entry",
			cfg:  queue.Config{Mode: "local", Queues: map[string]queue.Policy{"orders": {MaxAttempts: -1}}},
			key:  "queues.orders.max_attempts",
		},
		{
			name: "unknown on_exhausted in a queue entry",
			cfg:  queue.Config{Mode: "local", Queues: map[string]queue.Policy{"orders": {OnExhausted: "requeue"}}},
			key:  "queues.orders.on_exhausted",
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

	require.NoError(t, configvalidator.Validate(&queue.Config{
		Mode:        "local",
		OnExhausted: "drop",
		Queues:      map[string]queue.Policy{"orders": {OnExhausted: "dead_letter", Concurrency: 4}},
	}))
}
