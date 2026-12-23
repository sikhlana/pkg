package schedule

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires schedule's Module, settings and jobs.
var wiring = fxwiring.For("schedule")

// registeredParams is the input of the check [Module] runs on the names [ProvideJob] and [ProvideSource] register.
type registeredParams struct {
	fx.In

	Names []registered `group:"schedule:job::registered"`
}

// Module provides one [*Scheduler], built with the [Settings] [WithSettings] or [AsSettings] give, or the defaults
// without them, over the jobs in [JobGroup] and the *lock.Locker lock's Module provides. It fails startup with
// [ErrDuplicateJob] for a name [ProvideJob] and [ProvideSource] register twice, while the app is built and without
// building any job's constructor; a [Job] annotated into JobGroup directly is checked when the Scheduler is built.
// Listing it runs nothing: a command runs its jobs only with [ProvideRunner].
var Module = wiring.Singleton(New, fx.Invoke(checkRegistered))

// checkRegistered returns [ErrDuplicateJob] for each name [ProvideJob] and [ProvideSource] register more than once.
func checkRegistered(p registeredParams) error {
	names := make([]string, 0, len(p.Names))

	for _, n := range p.Names {
		names = append(names, string(n))
	}

	return duplicates(names)
}
