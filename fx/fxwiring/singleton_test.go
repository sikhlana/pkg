package fxwiring_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/fx/fxwiring"
	"go.saifmahmud.name/pkg/fx/fxwiring/testdata/other"
)

// Settings is a singleton module's developer settings.
type Settings struct{ Level int }

// config is a singleton module's operator config.
type config struct{ value string }

// service is a singleton module's value, recording what its build was given.
type service struct {
	cfg      config
	settings Settings
	dep      *dep
}

// serviceParams is a singleton build's own dependencies.
type serviceParams struct {
	fx.In

	Dep *dep
}

// singletonShapes are the build shapes Singleton takes, each with the service it builds from cfg, s and d.
var singletonShapes = map[string]struct {
	build any
	want  func(cfg config, s Settings, d *dep) *service
}{
	"settings": {
		build: func(s Settings) *service { return &service{settings: s} },
		want:  func(_ config, s Settings, _ *dep) *service { return &service{settings: s} },
	},
	"config and settings": {
		build: func(cfg config, s Settings) *service { return &service{cfg: cfg, settings: s} },
		want:  func(cfg config, s Settings, _ *dep) *service { return &service{cfg: cfg, settings: s} },
	},
	"config, settings and params": {
		build: func(cfg config, s Settings, p serviceParams) (*service, error) {
			return &service{cfg: cfg, settings: s, dep: p.Dep}, nil
		},
		want: func(cfg config, s Settings, d *dep) *service { return &service{cfg: cfg, settings: s, dep: d} },
	},
}

func TestSingletonReceivesSuppliedSettings(t *testing.T) {
	t.Parallel()

	for name, shape := range singletonShapes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg, d := config{value: "from-config"}, &dep{id: "shared"}

			var got *service

			app := fxtest.New(t,
				wiring.Singleton(shape.build),
				fx.Supply(cfg, d),
				fxwiring.Settings(wiring, Settings{Level: 3}),
				fx.Invoke(func(s *service) { got = s }),
			)
			app.RequireStart()
			app.RequireStop()

			assert.Equal(t, shape.want(cfg, Settings{Level: 3}, d), got)
		})
	}
}

func TestSingletonReceivesZeroSettingsWhenNoneSupplied(t *testing.T) {
	t.Parallel()

	for name, shape := range singletonShapes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg, d := config{value: "from-config"}, &dep{id: "shared"}

			var got *service

			app := fxtest.New(t,
				wiring.Singleton(shape.build),
				fx.Supply(cfg, d),
				fx.Invoke(func(s *service) { got = s }),
			)
			app.RequireStart()
			app.RequireStop()

			assert.Equal(t, shape.want(cfg, Settings{}, d), got)
		})
	}
}

func TestSingletonSettingsSuppliedTwiceFailStartup(t *testing.T) {
	t.Parallel()

	for name, shape := range singletonShapes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := failing(
				wiring.Singleton(shape.build),
				fx.Supply(config{}, &dep{}),
				fxwiring.Settings(wiring, Settings{Level: 1}),
				fxwiring.Settings(wiring, Settings{Level: 2}),
				fx.Invoke(func(*service) {}),
			)

			require.ErrorContains(t, app.Err(), `already provided`)
			assert.ErrorContains(t, app.Err(), `fxwiring_test.Settings[name="test:settings::supplied"]`)
		})
	}
}

func TestSingletonSettingsFromAConstructor(t *testing.T) {
	t.Parallel()

	var got *service

	app := fxtest.New(t,
		wiring.Singleton(func(cfg config, s Settings) *service { return &service{cfg: cfg, settings: s} }),
		fx.Supply(config{value: "from-config"}),
		fx.Provide(fxwiring.AsSettings[Settings](wiring, func(cfg config) Settings {
			return Settings{Level: len(cfg.value)}
		})),
		fx.Invoke(func(s *service) { got = s }),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, Settings{Level: len("from-config")}, got.settings)
}

func TestSingletonSettingsConstructorMissingADependencyFailsStartup(t *testing.T) {
	t.Parallel()

	type region struct{}

	settings := fx.Provide(fxwiring.AsSettings[Settings](wiring, func(cfg config) Settings {
		return Settings{Level: len(cfg.value)}
	}))

	for name, tc := range map[string]struct {
		opts    fx.Option
		missing string
	}{
		"its own": {settings, "missing type: fxwiring_test.config"},
		"its dependency's": {
			fx.Options(settings, fx.Provide(func(region) config { return config{} })),
			"missing type: fxwiring_test.region",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := failing(
				wiring.Singleton(func(s Settings) *service { return &service{settings: s} }),
				tc.opts,
				fx.Invoke(func(*service) {}),
			)

			require.ErrorContains(t, app.Err(), tc.missing)
			assert.ErrorContains(t, app.Err(), "test:settings::", "the error names the module's settings")
		})
	}
}

func TestSettingsConstructorOfAnUnusedModuleIsNotRun(t *testing.T) {
	t.Parallel()

	fxtest.New(t,
		wiring.Singleton(func(s Settings) *service { return &service{settings: s} }),
		fx.Provide(fxwiring.AsSettings[Settings](wiring, func(config) (Settings, error) {
			return Settings{}, errors.New("no settings")
		})),
	).RequireStart().RequireStop()
}

func TestSettingsConstructorsSuppliedTwiceFailStartupUnused(t *testing.T) {
	t.Parallel()

	constructor := func() Settings { return Settings{Level: 1} }

	for name, second := range map[string]fx.Option{
		"a constructor": fx.Provide(fxwiring.AsSettings[Settings](wiring, constructor)),
		"a value":       fxwiring.Settings(wiring, Settings{Level: 2}),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := failing(
				wiring.Singleton(func(s Settings) *service { return &service{settings: s} }),
				fx.Provide(fxwiring.AsSettings[Settings](wiring, constructor)),
				second,
			)

			require.ErrorContains(t, app.Err(), `already provided`)
			assert.ErrorContains(t, app.Err(), `fxwiring_test.Settings[name="test:settings::supplied"]`)
		})
	}
}

func TestSettingsConstructorKeepsItsShape(t *testing.T) {
	t.Parallel()

	type extra struct{ level int }

	var (
		got  *service
		more extra
		runs int
	)

	fxtest.New(t,
		wiring.Singleton(func(s Settings) *service { return &service{settings: s} }),
		fx.Supply(&dep{id: "shared"}),
		fx.Provide(fxwiring.AsSettings[Settings](wiring, func(p serviceParams, _ ...config) (Settings, extra, error) {
			runs++

			return Settings{Level: len(p.Dep.id)}, extra{level: 1}, nil
		})),
		fx.Populate(&got, &more),
	).RequireStart().RequireStop()

	assert.Equal(t, Settings{Level: len("shared")}, got.settings)
	assert.Equal(t, extra{level: 1}, more, "its other results are still provided")
	assert.Equal(t, 1, runs)
}

func TestSingletonHoldsFurtherOptions(t *testing.T) {
	t.Parallel()

	var got *service

	app := fxtest.New(t,
		wiring.Singleton(func(s Settings) *service { return &service{settings: s} },
			fx.Invoke(func(s *service) { got = s })),
	)
	app.RequireStart()
	app.RequireStop()

	assert.NotNil(t, got)
}

func TestSingletonBuildOfTheWrongShapeFailsStartup(t *testing.T) {
	t.Parallel()

	builds := map[string]any{
		"nil":                     nil,
		"not a func":              42,
		"no inputs":               func() *service { return nil },
		"config and params":       func(config, serviceParams) *service { return nil },
		"config last":             func(Settings, config) *service { return nil },
		"params before settings":  func(serviceParams, Settings) *service { return nil },
		"settings only in params": func(serviceParams) *service { return nil },
		"variadic":                func(config, ...Settings) *service { return nil },
		"no result":               func(Settings) {},
		"only an error":           func(Settings) error { return nil },
		"two values":              func(Settings) (*service, *service) { return nil, nil },
	}

	for name, build := range builds {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := failing(wiring.Singleton(build), fx.Supply(config{}, &dep{}))

			require.ErrorIs(t, app.Err(), fxwiring.ErrInvalidBuild)
			require.ErrorContains(t, app.Err(), "invalid build: test: build is ")
			assert.ErrorContains(t, app.Err(), "not a func taking its graph inputs, then a struct named Settings")
		})
	}
}

func TestSettingsHelpersPanicUnlessTheirTypeIsAStructNamedSettings(t *testing.T) {
	t.Parallel()

	assert.PanicsWithValue(t,
		"fxwiring: Settings: wiring test: *fxwiring_test.Settings is not a struct named Settings",
		func() { fxwiring.Settings(wiring, &Settings{Level: 7}) })
	assert.PanicsWithValue(t,
		"fxwiring: Settings: wiring test: fxwiring_test.config is not a struct named Settings",
		func() { fxwiring.Settings(wiring, config{}) })
	assert.PanicsWithValue(t,
		"fxwiring: AsSettings: wiring test: *fxwiring_test.Settings is not a struct named Settings",
		func() { fxwiring.AsSettings[*Settings](wiring, &Settings{Level: 7}) })
}

func TestAsSettingsPanicsOnAnotherType(t *testing.T) {
	t.Parallel()

	values := map[string]struct {
		value any
		want  string
	}{
		"another package's settings": {other.Settings{Level: 7}, "other.Settings"},
		"another package's constructor": {
			func() other.Settings { return other.Settings{Level: 7} },
			"func() other.Settings",
		},
		"pointer constructor": {
			func() *Settings { return &Settings{Level: 7} },
			"func() *fxwiring_test.Settings",
		},
		"config constructor": {func() (config, error) { return config{}, nil }, "func() (fxwiring_test.config, error)"},
		"pointer":            {&Settings{Level: 7}, "*fxwiring_test.Settings"},
		"config":             {config{}, "fxwiring_test.config"},
		"nil":                {nil, "<nil>"},
	}

	for name, tc := range values {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.PanicsWithValue(t,
				"fxwiring: AsSettings: wiring test: "+tc.want+
					" is neither fxwiring_test.Settings nor a constructor returning it first",
				func() { fxwiring.AsSettings[Settings](wiring, tc.value) })
		})
	}
}

func TestAsSettingsTakesTheModulesSettings(t *testing.T) {
	t.Parallel()

	values := map[string]struct {
		option fx.Option
		want   Settings
	}{
		"value": {
			fx.Supply(fxwiring.AsSettings[Settings](wiring, Settings{Level: 5})),
			Settings{Level: 5},
		},
		"constructor": {
			fx.Provide(fxwiring.AsSettings[Settings](wiring, func() Settings { return Settings{Level: 6} })),
			Settings{Level: 6},
		},
		"constructor with an error": {
			fx.Provide(
				fxwiring.AsSettings[Settings](wiring, func() (Settings, error) { return Settings{Level: 4}, nil }),
			),
			Settings{Level: 4},
		},
	}

	for name, tc := range values {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var got *service

			app := fxtest.New(t,
				wiring.Singleton(func(s Settings) *service { return &service{settings: s} }),
				tc.option,
				fx.Invoke(func(s *service) { got = s }),
			)
			app.RequireStart()
			app.RequireStop()

			assert.Equal(t, tc.want, got.settings)
		})
	}
}
