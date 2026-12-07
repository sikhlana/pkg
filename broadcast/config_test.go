package broadcast_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/config/configvalidator"
)

func TestConfigDefaults(t *testing.T) {
	t.Parallel()

	size, interval, timeout := broadcast.Resolved(broadcast.Config{Mode: "local"})

	assert.Equal(t, broadcast.DefaultQueueSize, size)
	assert.Equal(t, broadcast.DefaultHeartbeatInterval, interval)
	assert.Equal(t, 30*time.Second, timeout)
}

func TestConfigTimeoutDefaultFollowsTheInterval(t *testing.T) {
	t.Parallel()

	_, interval, timeout := broadcast.Resolved(broadcast.Config{HeartbeatInterval: time.Second})

	assert.Equal(t, time.Second, interval)
	assert.Equal(t, 3*time.Second, timeout)
}

func TestConfigSetValuesWin(t *testing.T) {
	t.Parallel()

	size, interval, timeout := broadcast.Resolved(broadcast.Config{
		QueueSize:         7,
		HeartbeatInterval: time.Second,
		HeartbeatTimeout:  5 * time.Second,
	})

	assert.Equal(t, 7, size)
	assert.Equal(t, time.Second, interval)
	assert.Equal(t, 5*time.Second, timeout)
}

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cfg  broadcast.Config
		key  string
	}{
		{name: "mode unset", cfg: broadcast.Config{}, key: "mode"},
		{name: "negative queue_size", cfg: broadcast.Config{Mode: "local", QueueSize: -1}, key: "queue_size"},
		{
			name: "negative heartbeat_interval",
			cfg:  broadcast.Config{Mode: "local", HeartbeatInterval: -time.Second},
			key:  "heartbeat_interval",
		},
		{
			name: "negative heartbeat_timeout",
			cfg:  broadcast.Config{Mode: "local", HeartbeatTimeout: -time.Second},
			key:  "heartbeat_timeout",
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

	require.NoError(t, configvalidator.Validate(&broadcast.Config{Mode: "local"}))
}
