package schedule

import "time"

// CheckSchedule runs the schedule check on the cron expression expr in the timezone tz, at the present, and returns its
// schedule's Next, which works in the schedule's Location.
func CheckSchedule(expr, tz string) (func(t time.Time) time.Time, error) {
	t, err := checkSchedule(expr, tz, "", time.Now(), time.LoadLocation)
	if err != nil {
		return nil, err
	}

	return t.spec.Next, nil
}

// SetNow makes s read the present through now, as a replica whose clock is off would. Call it before the runner runs.
func SetNow(s *Scheduler, now func() time.Time) {
	s.now = now
}

// SetBeforeFire makes s's loop call fn after its timer fires and before it handles the fired items. Call it before the
// runner runs.
func SetBeforeFire(s *Scheduler, fn func()) {
	s.beforeFire = fn
}
