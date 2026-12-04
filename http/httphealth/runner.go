package httphealth

import (
	"context"
	"fmt"

	"go.uber.org/fx"

	"github.com/sikhlana/pkg/http/httpserver"
	"github.com/sikhlana/pkg/kernelrun"
)

// DefaultRunnerName is the kernelrun runner ProvideRunner registers, and the server name on the health server's
// records.
const DefaultRunnerName = "httphealth"

// runnerParams is the health runner's input.
type runnerParams struct {
	fx.In

	Lifecycle fx.Lifecycle
	Server    *httpserver.Server   `name:"httphealth:server::built"`
	Running   []httpserver.Running `group:"httpserver:running"`
}

// ProvideRunner opts the command it's listed in in to running the health server, as the kernelrun runner
// DefaultRunnerName. The server is built from Config and binds its address while the app starts, so a bind failure
// fails startup naming the address, and a started app answers probes. Once the runner's context ends, the server keeps
// answering until every server in httpserver.RunningGroup is done, so probes see readiness fail rather than a refused
// connection through their drain, and only then drains and returns. A listener it bound but never served is released
// when the app stops.
func ProvideRunner() fx.Option {
	return kernelrun.ProvideRunner(DefaultRunnerName, func(p runnerParams) kernelrun.Func {
		p.Lifecycle.Append(fx.Hook{
			OnStart: func(ctx context.Context) error {
				if err := p.Server.Listen(ctx); err != nil {
					return fmt.Errorf("binding health server: %w", err)
				}

				return nil
			},
			OnStop: func(context.Context) error {
				return p.Server.Close()
			},
		})

		return func(ctx context.Context) error {
			serveCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
			defer stop()

			go stopLast(ctx, serveCtx, stop, p.Running)

			return p.Server.Serve(serveCtx)
		}
	})
}

// stopLast calls stop once ctx has ended and every running server is done. It returns early when serveCtx ends first,
// because the health server stopped serving on its own.
func stopLast(ctx, serveCtx context.Context, stop context.CancelFunc, running []httpserver.Running) {
	select {
	case <-ctx.Done():
	case <-serveCtx.Done():
		return
	}

	for _, r := range running {
		select {
		case <-r.Server.Done():
		case <-serveCtx.Done():
			return
		}
	}

	stop()
}
