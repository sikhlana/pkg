package kernelrun_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"
)

func TestProvideRunnerTakesAGraphValue(t *testing.T) {
	var got string

	err := run(t, kernelrun.Options{},
		fx.Supply("from the graph"),
		kernelrun.ProvideRunner("api", func(s string) kernelrun.Func {
			return func(context.Context) error {
				got = s

				return nil
			}
		}),
	)

	require.NoError(t, err)
	assert.Equal(t, "from the graph", got)
}

func TestWithRunnerRunsTheValue(t *testing.T) {
	var ran bool

	err := run(t, kernelrun.Options{}, kernelrun.WithRunner("api", func(context.Context) error {
		ran = true

		return nil
	}))

	require.NoError(t, err)
	assert.True(t, ran)
}

func TestProvideRunnerTwiceInOneApp(t *testing.T) {
	ran := make(chan string, 2)

	runner := func(name string) kernelrun.Func {
		return func(ctx context.Context) error {
			ran <- name

			return waitDone(ctx)
		}
	}

	err := run(t, kernelrun.Options{},
		kernelrun.ProvideRunner("api", func() kernelrun.Func { return runner("api") }),
		kernelrun.ProvideRunner("worker", func() kernelrun.Func { return runner("worker") }),
		kernelrun.WithRunner("done", returnNil),
	)

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"api", "worker"}, []string{<-ran, <-ran})
}

func TestProvideRunnerForwardsAnnotations(t *testing.T) {
	var got string

	err := run(t, kernelrun.Options{},
		fx.Supply(fx.Annotate("hello", fx.ResultTags(`name:"greeting"`))),
		kernelrun.ProvideRunner("api", func(s string) kernelrun.Func {
			return func(context.Context) error {
				got = s

				return nil
			}
		}, fx.ParamTags(`name:"greeting"`)),
	)

	require.NoError(t, err)
	assert.Equal(t, "hello", got)
}

func TestProvideRunnerRejectsARepeatedResultTag(t *testing.T) {
	err := run(t, kernelrun.Options{},
		kernelrun.ProvideRunner("api", func() kernelrun.Func { return returnNil }, fx.ResultTags(`name:"mine"`)),
	)

	require.ErrorContains(t, err, "building the app")
	assert.ErrorContains(t, err, "cannot apply more than one line of ResultTags")
}

func TestRegistrationsMarkOneShotRunners(t *testing.T) {
	tests := []struct {
		name     string
		register func(kernelrun.Func) fx.Option
		oneShot  bool
	}{
		{
			name:     "WithRunner",
			register: func(f kernelrun.Func) fx.Option { return kernelrun.WithRunner("job", f) },
		},
		{
			name: "ProvideRunner",
			register: func(f kernelrun.Func) fx.Option {
				return kernelrun.ProvideRunner("job", func() kernelrun.Func { return f })
			},
		},
		{
			name:     "WithOneShot",
			register: func(f kernelrun.Func) fx.Option { return kernelrun.WithOneShot("job", f) },
			oneShot:  true,
		},
		{
			name: "ProvideOneShot",
			register: func(f kernelrun.Func) fx.Option {
				return kernelrun.ProvideOneShot("job", func() kernelrun.Func { return f })
			},
			oneShot: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				ran     bool
				runners []kernelrun.Runner
			)

			err := run(t, kernelrun.Options{},
				collectRunners(&runners),
				tt.register(func(context.Context) error {
					ran = true

					return nil
				}),
			)

			require.NoError(t, err)
			assert.True(t, ran)
			require.Len(t, runners, 1)
			assert.Equal(t, "job", runners[0].Name)
			assert.Equal(t, tt.oneShot, runners[0].OneShot)
		})
	}
}

func TestProvideOneShotForwardsAnnotations(t *testing.T) {
	var got string

	err := run(t, kernelrun.Options{},
		fx.Supply(fx.Annotate("hello", fx.ResultTags(`name:"greeting"`))),
		kernelrun.ProvideOneShot("import", func(s string) kernelrun.Func {
			return func(context.Context) error {
				got = s

				return nil
			}
		}, fx.ParamTags(`name:"greeting"`)),
	)

	require.NoError(t, err)
	assert.Equal(t, "hello", got)
}
