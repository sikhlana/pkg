package broadcast_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/config/configvalidator"
)

func TestSettingsDefaults(t *testing.T) {
	t.Parallel()

	size, every, wait := broadcast.Resolved(broadcast.Settings{})

	assert.Equal(t, broadcast.DefaultQueueSize, size)
	assert.Equal(t, broadcast.DefaultHeartbeatInterval, every)
	assert.Equal(t, 30*time.Second, wait)
}

func TestSettingsTimeoutDefaultFollowsTheInterval(t *testing.T) {
	t.Parallel()

	_, every, wait := broadcast.Resolved(broadcast.Settings{HeartbeatInterval: time.Second})

	assert.Equal(t, time.Second, every)
	assert.Equal(t, 3*time.Second, wait)
}

func TestSettingsSetValuesWin(t *testing.T) {
	t.Parallel()

	size, every, wait := broadcast.Resolved(broadcast.Settings{
		QueueSize:         7,
		HeartbeatInterval: time.Second,
		HeartbeatTimeout:  5 * time.Second,
	})

	assert.Equal(t, 7, size)
	assert.Equal(t, time.Second, every)
	assert.Equal(t, 5*time.Second, wait)
}

func TestSettingsChecked(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		settings broadcast.Settings
		key      string
	}{
		{name: "negative queue size", settings: broadcast.Settings{QueueSize: -1}, key: "Settings.QueueSize"},
		{
			name:     "negative heartbeat interval",
			settings: broadcast.Settings{HeartbeatInterval: -time.Second},
			key:      "Settings.HeartbeatInterval",
		},
		{
			name:     "negative heartbeat timeout",
			settings: broadcast.Settings{HeartbeatTimeout: -time.Second},
			key:      "Settings.HeartbeatTimeout",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := broadcast.NewReceiver(tt.settings, broadcast.ReceiverParams{Backend: (&hub{}).backend()})

			require.Error(t, err)

			e, ok := errors.AsType[*configvalidator.Error](err)

			require.True(t, ok)
			assert.Equal(t, tt.key, e.Key)
		})
	}
}

func TestSettingsReachTheModulesReceiver(t *testing.T) {
	t.Parallel()

	for name, opt := range map[string]fx.Option{
		"WithSettings": broadcast.WithSettings(broadcast.Settings{QueueSize: -1}),
		"AsSettings": fx.Provide(broadcast.AsSettings(func() broadcast.Settings {
			return broadcast.Settings{QueueSize: -1}
		})),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := buildErr(t, on(&hub{}, broadcast.Config{}, opt))

			require.Error(t, err)
			assert.Contains(t, err.Error(), "Settings.QueueSize")
		})
	}
}
