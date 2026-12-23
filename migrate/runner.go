package migrate

import (
	"context"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"
)

// DefaultRunnerName is the kernelrun runner name [ProvideRunner] registers under.
const DefaultRunnerName = "migrate"

// runnerParams is the input of the runner [ProvideRunner] registers.
type runnerParams struct {
	fx.In

	Migrator  *Migrator
	Databases []Database `group:"migrate:database"`
}

// ProvideRunner makes the command it's listed in migrate every database [ProvideDatabase] added, through
// [Migrator.UpAll], and then end: it registers the one-shot kernelrun runner [DefaultRunnerName], so a command that's
// interrupted before the last database is migrated fails with kernelrun.ErrInterrupted. Whatever UpAll refuses fails the
// app's build, before anything runs on a database.
func ProvideRunner() fx.Option {
	return kernelrun.ProvideOneShot(DefaultRunnerName, newRunner)
}

// newRunner checks the databases and returns the runner's body.
func newRunner(p runnerParams) (kernelrun.Func, error) {
	if _, err := p.Migrator.plan(p.Databases); err != nil {
		return nil, err
	}

	return func(ctx context.Context) error {
		return p.Migrator.UpAll(ctx, p.Databases)
	}, nil
}
