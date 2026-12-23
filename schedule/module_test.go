package schedule_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/schedule"
)

func TestAJobAndASourceCantShareAName(t *testing.T) {
	t.Parallel()

	var built bool

	app := fx.New(base(
		schedule.ProvideJob("purge", "@hourly", func() func(context.Context) error {
			built = true

			return noop
		}),
		schedule.ProvideSource("purge", func() schedule.Source {
			built = true

			return &fakeSource{}
		}),
	))

	err := app.Err()

	require.ErrorIs(t, err, schedule.ErrDuplicateJob)
	require.ErrorContains(t, err, `"purge"`)
	assert.False(t, built, "the check builds neither constructor")
}

func TestModuleTakesSettings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		opt  fx.Option
	}{
		{name: "WithSettings", opt: schedule.WithSettings(schedule.Settings{RefreshInterval: -1})},
		{name: "AsSettings", opt: fx.Supply(schedule.AsSettings(schedule.Settings{RefreshInterval: -1}))},
		{name: "AsSettings with a constructor", opt: fx.Provide(schedule.AsSettings(func() schedule.Settings {
			return schedule.Settings{RefreshInterval: -1}
		}))},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.ErrorContains(t, startErr(t, tt.opt), "Settings.RefreshInterval")
		})
	}
}
