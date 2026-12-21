package schedule_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/schedule"
)

// TestScheduleKeepsItsZoneWhenTheLocalZoneChanges reassigns time.Local, so it doesn't run in parallel.
func TestScheduleKeepsItsZoneWhenTheLocalZoneChanges(t *testing.T) {
	next, err := schedule.CheckSchedule("0 9 * * *", "Europe/Paris")
	require.NoError(t, err)

	setLocal(t, "America/New_York")

	paris := zone(t, "Europe/Paris")
	tick := next(time.Date(2027, 6, 1, 12, 0, 0, 0, time.UTC))

	assert.Equal(t, time.Date(2027, 6, 2, 9, 0, 0, 0, paris), tick.In(paris))
}

func TestScheduleChecksAPrefixWithoutPanicking(t *testing.T) {
	t.Parallel()

	assert.NotPanics(t, func() {
		_, err := schedule.CheckSchedule("CRON_TZ=Europe/London", "")

		assert.ErrorIs(t, err, schedule.ErrInvalidSchedule)
	})
}
