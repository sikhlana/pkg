package migrate

import (
	"context"
	"log/slog"
	"time"

	"go.uber.org/fx"
)

// startReserve is how much of the app's time to start a start hook leaves unused. fx gives up on a hook the moment that
// time is over, losing its error and running no stop hook, so the hook ends its own work earlier.
const startReserve = time.Second

// startHookParams is the input of the invoke [ProvideStartHook] registers.
type startHookParams struct {
	fx.In

	Lifecycle fx.Lifecycle
	Picked    pickedParams
}

// ProvideStartHook makes the app migrate the groups called names, in that order, while it starts, as [Migrator.UpAll]
// does, before any of its runners start. In the options every command shares it covers each command, and in one
// command's only that one. No other group is built. A group that fails fails the start, so none of the command's work
// runs.
//
// It runs after the start hooks of what its groups are built from, such as a pool's ping, and of every module built
// before it, so list it ahead of modules that read its tables as they start. The app's start timeout bounds it, waiting
// for a lock included: it stops a second before the timeout, or half way there when less than two seconds are left,
// with an error naming the group and matching [context.DeadlineExceeded]. On MySQL a schema change it cuts off can still
// finish on the server without being recorded, which fails every later run until it's put right by hand, so a slow one
// belongs in a command that isn't under the start timeout.
//
// It logs databases that are already up to date at debug, so a tool whose every command has it doesn't print a line
// each time. Startup fails as [ProvideRunner]'s does.
func ProvideStartHook(names ...string) fx.Option {
	return pick(names, fx.Invoke(addStartHook))
}

// addStartHook checks the groups picked and adds the hook that migrates them.
func addStartHook(p startHookParams) error {
	groups, err := p.Picked.groups()
	if err != nil {
		return err
	}

	p.Lifecycle.Append(fx.StartHook(func(ctx context.Context) error {
		ctx, cancel := beforeDeadline(ctx)
		defer cancel()

		return p.Picked.Migrator.upAll(ctx, slog.LevelDebug, groups)
	}))

	return nil
}

// beforeDeadline returns ctx ending startReserve before its deadline, or half way to it when that's sooner than two
// startReserves away. Without a deadline it's ctx.
func beforeDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()

	if !ok {
		return ctx, func() {}
	}

	return context.WithDeadline(ctx, deadline.Add(-min(startReserve, time.Until(deadline)/2)))
}
