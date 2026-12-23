package schedule_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/schedule"
)

func TestANegativeRefreshIntervalFailsStartup(t *testing.T) {
	t.Parallel()

	err := startErr(t, schedule.WithSettings(schedule.Settings{RefreshInterval: -time.Second}))

	assert.ErrorContains(t, err, "Settings.RefreshInterval")
}

func TestAZeroRefreshIntervalStarts(t *testing.T) {
	t.Parallel()

	assert.NoError(t, startErr(t, schedule.WithSettings(schedule.Settings{})))
}
