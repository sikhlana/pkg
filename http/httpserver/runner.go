package httpserver

import (
	"context"
	"fmt"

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

// ProvideRunner opts the command it's listed in in to running the server name, as the kernelrun runner
// "httpserver:<name>", and adds it to RunningGroup. The server binds its address while the app starts, so a bind
// failure fails startup and a started app is accepting connections; it serves until the runner's context ends, then
// drains; and a listener it bound but never served, because a later start step failed, is released when the app
// stops. Naming a server no ProvideServer provides fails startup with ErrUnknownServer, and an invalid name with
// ErrInvalidName.
func ProvideRunner(name string) fx.Option {
	if err := wiring.CheckName(name); err != nil {
		return fx.Error(err)
	}

	running := fx.Provide(fx.Annotate(func(s *Server) (Running, error) {
		if s == nil {
			return Running{}, fmt.Errorf("%w: %q", ErrUnknownServer, name)
		}

		return Running{Name: name, Server: s}, nil
	}, fx.ParamTags(NameTag(name)+` optional:"true"`), fx.ResultTags(RunningGroup)))

	run := kernelrun.ProvideRunner("httpserver:"+name, func(lc fx.Lifecycle, s *Server) (kernelrun.Func, error) {
		if s == nil {
			return nil, fmt.Errorf("%w: %q", ErrUnknownServer, name)
		}

		lc.Append(fx.Hook{
			OnStart: func(ctx context.Context) error {
				if err := s.Listen(ctx); err != nil {
					return fmt.Errorf("binding server %q: %w", name, err)
				}

				return nil
			},
			OnStop: func(context.Context) error {
				return s.Close()
			},
		})

		return s.Serve, nil
	}, fx.ParamTags("", NameTag(name)+` optional:"true"`))

	return fx.Options(running, run)
}
