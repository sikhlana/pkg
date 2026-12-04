package httphealth

import (
	"fmt"
	"log/slog"
	"slices"

	"go.uber.org/fx"

	"github.com/sikhlana/pkg/http/httpserver"
)

// builtServer names the health server inside the graph, for ProvideRunner.
const builtServer = `name:"httphealth:server::built"`

// Module provides the Checker and the Handler, and the health server, which is built only in a command that lists
// ProvideRunner. Before the app starts, the Checker follows every server in httpserver.RunningGroup. The server is
// built from Config through an httpserver Provider of its own, not the app's, so a decoration of the app's Provider
// doesn't reach it, and it logs through the app's *slog.Logger when there is one.
var Module = fx.Module("httphealth",
	fx.Provide(New, NewHandler),
	fx.Provide(fx.Annotate(newServer, fx.ResultTags(builtServer))),
	fx.Invoke(follow),
)

// followParams is follow's input.
type followParams struct {
	fx.In

	Checker *Checker
	Running []httpserver.Running `group:"httpserver:running"`
}

// follow has the Checker follow the servers the command runs. It's an invoke, not part of New, because a server the
// command runs may serve the probes, and so depend on the Checker through the Handler.
func follow(p followParams) error {
	return p.Checker.Follow(p.Running...)
}

// serverParams is newServer's input.
type serverParams struct {
	fx.In

	Config  Config
	Handler *Handler
	Logger  *slog.Logger `optional:"true"`
}

// newServer builds the health server.
func newServer(p serverParams) (*httpserver.Server, error) {
	s, err := httpserver.NewProvider(httpserver.ProviderParams{Logger: p.Logger})(
		p.Config.Config, p.Handler, httpserver.WithName(DefaultRunnerName),
	)
	if err != nil {
		return nil, fmt.Errorf("building health server: %w", err)
	}

	return s, nil
}

// AsComponentName annotates v, a string or a constructor returning one, as the component name readiness reports. Wrap
// it in fx.Supply or fx.Provide.
func AsComponentName(v any) any {
	return fx.Annotate(v, fx.ResultTags(`name:"httphealth:component_name"`))
}

// WithComponentName supplies the component name readiness reports.
func WithComponentName(name string) fx.Option {
	return fx.Supply(AsComponentName(name))
}

// AsComponentVersion annotates v, a string or a constructor returning one, as the component version readiness reports.
// Wrap it in fx.Supply or fx.Provide.
func AsComponentVersion(v any) any {
	return fx.Annotate(v, fx.ResultTags(`name:"httphealth:component_version"`))
}

// WithComponentVersion supplies the component version readiness reports.
func WithComponentVersion(version string) fx.Option {
	return fx.Supply(AsComponentVersion(version))
}

// AsTracing annotates v, a bool or a constructor returning one, as the switch that traces readiness checks through
// the graph's trace.TracerProvider. Wrap it in fx.Supply or fx.Provide.
func AsTracing(v any) any {
	return fx.Annotate(v, fx.ResultTags(`name:"httphealth:tracing"`))
}

// WithTracing traces readiness checks through the graph's trace.TracerProvider: on with no argument, or as enabled
// says. With tracing on and no tracer provider in the graph, startup fails with ErrNoTracerProvider.
func WithTracing(enabled ...bool) fx.Option {
	return fx.Supply(AsTracing(!slices.Contains(enabled, false)))
}

// checkName returns ErrInvalidName for an empty name, or one with a character other than an ASCII letter, a digit,
// "-", "_" or ".".
func checkName(name string) error {
	valid := name != ""

	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			valid = false
		}
	}

	if !valid {
		return fmt.Errorf("%w: %q", ErrInvalidName, name)
	}

	return nil
}
