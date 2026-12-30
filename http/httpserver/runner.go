package httpserver

import (
	"context"
	"fmt"
	"slices"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"
)

// RunningGroup is the fx group tag that lists the servers the command runs, for a module that watches them, such as
// a readiness check. Only ProvideRunner adds to it, so a server joins only in the commands that run it; there's
// deliberately no helper to add one by hand, since a server in the group that nothing runs would never be ready.
const RunningGroup = `group:"httpserver:running"`

// Running is a member of RunningGroup: a server the command runs, with the name it was provided under.
type Running struct {
	Name   string
	Server *Server
}

// known is what a runner takes before its server, so a name no server has fails with ErrUnknownServer. An optional
// server alone can't tell that apart from one that can't be built: fx leaves both nil, and drops the second's error.
// The server itself comes in a Running, since fx refuses a constructor whose own input is missing before it builds any
// of the others.
type known struct{}

// ProvideRunner opts the command it's listed in in to running the server name, as the kernelrun runner
// "httpserver:<name>", and adds it to RunningGroup. The server binds its address while the app starts, so a bind
// failure fails startup and a started app is accepting connections; it serves until the runner's context ends, then
// drains; and a listener it bound but never served, because a later start step failed, is released when the app
// stops. Naming a server no ProvideServer provides fails startup with ErrUnknownServer, and an invalid name with
// ErrInvalidName. A server that can't be built, such as one whose constructor takes a type nothing provides, fails
// startup with its own error.
func ProvideRunner(name string) fx.Option {
	if err := wiring.CheckName(name); err != nil {
		return fx.Error(err)
	}

	return wiring.Module(
		fx.Provide(
			fx.Private,
			fx.Annotate(func(s *Server, names []string) (known, error) {
				if s == nil && !slices.Contains(names, name) {
					return known{}, fmt.Errorf("%w: %q", ErrUnknownServer, name)
				}

				return known{}, nil
			}, fx.ParamTags(NameTag(name)+` optional:"true"`, serverNames)),
			fx.Annotate(func(s *Server) Running {
				return Running{Name: name, Server: s}
			}, fx.ParamTags(NameTag(name))),
		),
		fx.Provide(fx.Annotate(func(_ known, r Running) Running { return r }, fx.ResultTags(RunningGroup))),
		kernelrun.ProvideRunner("httpserver:"+name, func(lc fx.Lifecycle, _ known, r Running) kernelrun.Func {
			lc.Append(fx.StartStopHook(
				func(ctx context.Context) error {
					if err := r.Server.Listen(ctx); err != nil {
						return fmt.Errorf("binding server %q: %w", name, err)
					}

					return nil
				},
				r.Server.Close,
			))

			return r.Server.Serve
		}),
	)
}
