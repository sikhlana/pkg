package schedule

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"
)

// DefaultRunnerName is the kernelrun runner name [ProvideRunner] registers the scheduler under.
const DefaultRunnerName = "schedule"

// runnerParams is the input of the runner [ProvideRunner] registers.
type runnerParams struct {
	fx.In

	Lifecycle fx.Lifecycle

	// Scheduler takes the Locker, so the stop hook the runner appends runs before the Locker closes its store.
	Scheduler *Scheduler
}

// ProvideRunner opts the command it's listed in in to running its jobs, as the kernelrun runner [DefaultRunnerName],
// whose body is [Scheduler.Serve]: it reads each source and starts each job's and entry's runs at their ticks until its
// context ends, then starts no further tick and returns once its loop and source reads have. Runs see their contexts
// cancelled with the runner's, and the app's stop calls [Scheduler.Stop], waiting for the runs in flight until its own
// deadline and abandoning any still running then. A command without it runs nothing.
func ProvideRunner() fx.Option {
	return kernelrun.ProvideRunner(DefaultRunnerName, func(p runnerParams) kernelrun.Func {
		p.Lifecycle.Append(fx.Hook{OnStop: p.Scheduler.Stop})

		return p.Scheduler.Serve
	})
}
