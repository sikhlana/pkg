package migrate

import (
	"context"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"
)

// DefaultRunnerName is the kernelrun runner name [ProvideRunner] registers under.
const DefaultRunnerName = "migrate"

// ProvideRunner makes the command it's listed in migrate the groups called names, in that order, through
// [Migrator.UpAll], and then end. No other group is built. It registers the one-shot kernelrun runner
// [DefaultRunnerName], so a command that's interrupted before the last group is migrated fails with
// kernelrun.ErrInterrupted, and a command has one: list all of its groups in one call.
//
// Startup fails, before anything runs on a database, with [ErrUnknownGroup] for a name [ProvideGroup] hasn't defined,
// [ErrInvalidName] for an invalid one, [ErrNothingToMigrate] without names, and with whatever UpAll refuses.
func ProvideRunner(names ...string) fx.Option {
	return pick(names, kernelrun.ProvideOneShot(DefaultRunnerName, newRunner))
}

// newRunner checks the groups picked and returns the runner's body.
func newRunner(p pickedParams) (kernelrun.Func, error) {
	groups, err := p.groups()
	if err != nil {
		return nil, err
	}

	return func(ctx context.Context) error {
		return p.Migrator.UpAll(ctx, groups...)
	}, nil
}
