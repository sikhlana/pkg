package schedule_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/schedule"
)

func TestProvideJobRefusesAnInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"Purge.Sessions", "", strings.Repeat("a", 65)} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := startErr(t, schedule.ProvideJob(name, "@hourly", func() func(context.Context) error { return noop }))

			require.ErrorIs(t, err, schedule.ErrInvalidName)
			assert.ErrorContains(t, err, name)
		})
	}
}

func TestProvideJobAcceptsA64ByteName(t *testing.T) {
	t.Parallel()

	name := strings.Repeat("a", 64)

	assert.NoError(t, startErr(t, schedule.ProvideJob(name, "@hourly", func() func(context.Context) error {
		return noop
	})))
}

func TestProvideSourceRefusesAnInvalidName(t *testing.T) {
	t.Parallel()

	err := startErr(t, schedule.ProvideSource("Digests", func() schedule.Source { return &fakeSource{} }))

	require.ErrorIs(t, err, schedule.ErrInvalidName)
	assert.ErrorContains(t, err, "Digests")
}

func TestAJobWithAnInvalidScheduleFailsStartup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		opt  fx.Option
	}{
		{
			name: "ProvideJob",
			opt:  schedule.ProvideJob("purge", "@every 1h", func() func(context.Context) error { return noop }),
		},
		{name: "a Job in JobGroup", opt: direct(schedule.NewJob("purge", "@every 1h", noop))},
		{
			name: "ProvideJob's timezone",
			opt: schedule.ProvideJob("purge", "@daily", func() func(context.Context) error { return noop },
				schedule.WithTimezone("Local")),
		},
		{
			name: "ProvideSource's timezone",
			opt: schedule.ProvideSource("purge", func() schedule.Source { return &fakeSource{} },
				schedule.WithTimezone("Mars/Olympus")),
		},
		{
			name: "a source in JobGroup",
			opt:  direct(schedule.NewSourceJob("purge", &fakeSource{}, schedule.WithTimezone("Local"))),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := startErr(t, tt.opt)

			require.ErrorIs(t, err, schedule.ErrInvalidSchedule)
			assert.ErrorContains(t, err, "purge")
		})
	}
}

func TestProvideJobLeavesTheTimezoneToTheScheduler(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		opt  fx.Option
	}{
		{
			name: "ProvideJob",
			opt: schedule.ProvideJob("purge", "@daily", func() func(context.Context) error { return noop },
				schedule.WithTimezone("Not/A_Zone")),
		},
		{
			name: "ProvideSource",
			opt: schedule.ProvideSource("purge", func() schedule.Source { return newSource() },
				schedule.WithTimezone("Not/A_Zone")),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// No zone is loaded when the helper is called, which may be in package init, before time/tzdata registers
			// its zone data, so an app that never builds the Scheduler starts.
			require.NoError(t, fx.New(base(tt.opt)).Err())

			err := startErr(t, tt.opt)

			require.ErrorIs(t, err, schedule.ErrInvalidSchedule)
			require.ErrorContains(t, err, "purge")
			require.ErrorContains(t, err, "Not/A_Zone")
		})
	}
}

func TestProvideJobChecksTheNameAndSyntaxWhenCalled(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		opt  fx.Option
		want error
	}{
		{
			name: "@every",
			opt:  schedule.ProvideJob("purge", "@every 1h", func() func(context.Context) error { return noop }),
			want: schedule.ErrInvalidSchedule,
		},
		{
			name: "a prefix",
			opt:  schedule.ProvideJob("purge", "TZ=UTC 0 * * * *", func() func(context.Context) error { return noop }),
			want: schedule.ErrInvalidSchedule,
		},
		{
			name: "a malformed expression",
			opt:  schedule.ProvideJob("purge", "every day at 9", func() func(context.Context) error { return noop }),
			want: schedule.ErrInvalidSchedule,
		},
		{
			name: "a malformed job name",
			opt:  schedule.ProvideJob("Purge", "@daily", func() func(context.Context) error { return noop }),
			want: schedule.ErrInvalidName,
		},
		{
			name: "a malformed source name",
			opt:  schedule.ProvideSource("Digests", func() schedule.Source { return newSource() }),
			want: schedule.ErrInvalidName,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// The app never builds the Scheduler, so only a check made when the helper was called can fail it.
			require.ErrorIs(t, fx.New(base(tt.opt)).Err(), tt.want)
		})
	}
}

func TestAJobInJobGroupCantShareAProvidedName(t *testing.T) {
	t.Parallel()

	err := startErr(t,
		schedule.ProvideJob("purge", "@hourly", func() func(context.Context) error { return noop }),
		direct(schedule.NewJob("purge", "@daily", noop)),
	)

	require.ErrorIs(t, err, schedule.ErrDuplicateJob)
	assert.ErrorContains(t, err, `"purge"`)
}

func TestProvideJobIsBuiltOnlyWithTheScheduler(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		inject bool
	}{
		{name: "never injected", inject: false},
		{name: "injected", inject: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var job, source bool

			opts := []fx.Option{
				schedule.ProvideJob("purge", "@hourly", func() func(context.Context) error {
					job = true

					return noop
				}),
				schedule.ProvideSource("digests", func() *fakeSource {
					source = true

					return &fakeSource{}
				}),
			}

			if tt.inject {
				opts = append(opts, fx.Invoke(func(*schedule.Scheduler) {}))
			}

			app := fxtest.New(t, base(opts...))

			app.RequireStart().RequireStop()

			assert.Equal(t, tt.inject, job)
			assert.Equal(t, tt.inject, source)
		})
	}
}

func TestProvideJobConstructorErrorFailsStartup(t *testing.T) {
	t.Parallel()

	errBuild := assert.AnError

	err := startErr(t, schedule.ProvideJob("purge", "@hourly", func() (func(context.Context) error, error) {
		return nil, errBuild
	}))

	assert.ErrorIs(t, err, errBuild)
}
