package kernelrun

import (
	"context"

	"go.uber.org/fx"
)

const (
	// RunnerGroup is the fx group tag [Run] collects Runners from. [WithRunner], [ProvideRunner], [WithOneShot] and
	// [ProvideOneShot] register into it.
	RunnerGroup = `group:"kernelrun:runner"`

	// builtRunner names a [ProvideRunner] or [ProvideOneShot] constructor's result inside the private module that pairs
	// it with its name. builtParams carries the same tag.
	builtRunner = `name:"kernelrun:runner::built"`
)

// Func is a runner's body. It runs until its work is done or ctx is done, and its return, whatever it returns, stops
// the app. Returning nil, or ctx's error once ctx is done, is a clean exit; any other error is a crash. A one-shot
// runner the caller's context stopped, rather than another runner's return, crashes on anything but nil, with an
// error matching [ErrInterrupted].
type Func func(ctx context.Context) error

// Runner is a named Func, as Run collects it from RunnerGroup. The name identifies the runner in errors and logs, so
// it must be non-empty and unique within an app.
type Runner struct {
	Name string
	Func Func

	// OneShot marks work that only succeeds by finishing, such as a command's import or publish: when the caller's
	// context stops it, or ends the app's start before it runs, [Run] fails with [ErrInterrupted] instead of exiting
	// cleanly. Servers and other loops leave it false, so a signal still stops them cleanly.
	OneShot bool
}

// builtParams is the input of the adapter provide registers to pair a built Func with its name.
type builtParams struct {
	fx.In

	Func Func `name:"kernelrun:runner::built"`
}

// WithRunner registers f as the runner name.
func WithRunner(name string, f Func) fx.Option {
	return fx.Supply(fx.Annotate(Runner{Name: name, Func: f}, fx.ResultTags(RunnerGroup)))
}

// WithOneShot registers f as the one-shot runner name, which fails with [ErrInterrupted] when the caller's context
// stops it.
func WithOneShot(name string, f Func) fx.Option {
	return fx.Supply(fx.Annotate(Runner{Name: name, Func: f, OneShot: true}, fx.ResultTags(RunnerGroup)))
}

// ProvideRunner registers the Func that constructor builds from the graph as the runner name. The constructor can
// take any parameters fx can supply, and its first result must have the Func type. anns are applied to constructor
// after ProvideRunner's own result tag, for its inputs and hooks: fx.ParamTags to take a tagged dependency, fx.From,
// fx.OnStart, fx.OnStop. One that tags or converts the result conflicts with ProvideRunner's and fails startup.
func ProvideRunner(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return provide(Runner{Name: name}, constructor, anns)
}

// ProvideOneShot registers the Func that constructor builds from the graph as the one-shot runner name, which fails
// with [ErrInterrupted] when the caller's context stops it. constructor and anns work as they do for
// [ProvideRunner].
func ProvideOneShot(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return provide(Runner{Name: name, OneShot: true}, constructor, anns)
}

// provide registers r with the Func constructor builds into RunnerGroup, through a private module that keeps the
// built Func's tag from colliding with another runner's.
func provide(r Runner, constructor any, anns []fx.Annotation) fx.Option {
	return fx.Module(
		"kernelrun",
		fx.Provide(
			fx.Private,
			fx.Annotate(constructor, append([]fx.Annotation{fx.ResultTags(builtRunner)}, anns...)...),
		),
		fx.Provide(fx.Annotate(
			func(p builtParams) Runner {
				built := r
				built.Func = p.Func

				return built
			},
			fx.ResultTags(RunnerGroup),
		)),
	)
}
