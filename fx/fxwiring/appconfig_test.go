package fxwiring_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// configSource is the test module's own interface, which a Config of any sections implements.
type configSource interface {
	sectionsType() reflect.Type
}

// singleConfig is the operator config of a module an app has one instance of.
type singleConfig[S any] struct {
	Store  string
	Stores S
}

func (singleConfig[S]) sectionsType() reflect.Type {
	return reflect.TypeFor[S]()
}

// namedConfig is the operator config of a module an app has several instances of.
type namedConfig[S any] map[string]singleConfig[S]

func (namedConfig[S]) sectionsType() reflect.Type {
	return reflect.TypeFor[S]()
}

// noSections is the sections of an app whose stores take none.
type noSections struct{}

// configParams takes the config as a module does, one that gets none reading as one that's empty.
type configParams struct {
	fx.In

	Config configSource `name:"test:config::provided" optional:"true"`
}

// provideConfig is the test module's own ProvideConfig.
func provideConfig(constructor any, anns ...fx.Annotation) fx.Option {
	return wiring.ProvideConfig(constructor, configSource.sectionsType, anns...)
}

// configGiven returns the config the test module gets in an app built from opts, or nil.
func configGiven(t *testing.T, opts ...fx.Option) configSource {
	t.Helper()

	var got configSource

	app := fxtest.New(t, append(opts, wiring.Module(fx.Invoke(func(p configParams) { got = p.Config })))...)
	app.RequireStart()
	app.RequireStop()

	return got
}

func TestConfigIsBuiltFromTheGraph(t *testing.T) {
	t.Parallel()

	type loaded struct {
		Lock  singleConfig[sharedSections]
		Cache namedConfig[sharedSections]
	}

	single := singleConfig[sharedSections]{Store: "redis", Stores: sharedSections{redisSection{"a:6379"}}}
	cfg := loaded{Lock: single, Cache: namedConfig[sharedSections]{"sessions": single}}

	for name, tc := range map[string]struct {
		constructor any
		want        configSource
	}{
		"a struct":              {func(c loaded) singleConfig[sharedSections] { return c.Lock }, cfg.Lock},
		"a struct and an error": {func(c loaded) (singleConfig[sharedSections], error) { return c.Lock, nil }, cfg.Lock},
		"a map":                 {func(c loaded) namedConfig[sharedSections] { return c.Cache }, cfg.Cache},
		"a map and an error":    {func(c loaded) (namedConfig[sharedSections], error) { return c.Cache, nil }, cfg.Cache},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.want, configGiven(t, fx.Supply(cfg), provideConfig(tc.constructor)))
		})
	}
}

func TestConfigConstructorTakesItsAnnotatedInputs(t *testing.T) {
	t.Parallel()

	got := configGiven(t,
		fx.Supply(fx.Annotate("redis", fx.ResultTags(`name:"store"`))),
		provideConfig(func(store string) singleConfig[noSections] { return singleConfig[noSections]{Store: store} },
			fx.ParamTags(`name:"store"`)),
	)

	assert.Equal(t, singleConfig[noSections]{Store: "redis"}, got)
}

func TestConfigAnnotationsCannotTagTheResult(t *testing.T) {
	t.Parallel()

	app := failing(provideConfig(func() singleConfig[noSections] { return singleConfig[noSections]{} },
		fx.ResultTags(`name:"mine"`)))

	require.ErrorContains(t, app.Err(), "cannot apply more than one line of ResultTags")
}

func TestModuleGivenNoConfigIsBuiltAsIfItWereEmpty(t *testing.T) {
	t.Parallel()

	opts := []fx.Option{singleStores.Provide("disk", newSingleDisk), singleStore[noSections]()}
	empty := provideConfig(func() singleConfig[noSections] { return singleConfig[noSections]{} })

	got := storeBuilt(t, opts...)

	assert.Equal(t, &diskStore{}, got)
	assert.Equal(t, storeBuilt(t, append(opts, empty)...), got)
}

func TestConfigConstructorReturningAnotherTypeFailsStartup(t *testing.T) {
	t.Parallel()

	type embedsStruct struct {
		singleConfig[sharedSections]

		Redis redisSection
	}

	type embedsMap struct {
		namedConfig[sharedSections]

		Redis redisSection
	}

	type embedsPointer struct {
		*singleConfig[sharedSections]

		Redis redisSection
	}

	type embedsAnEmbedder struct{ embedsPointer }

	// The pointer is shallower than the wrapper's config, so its methods are the ones promoted.
	type embedsWrapperAndPointer struct {
		embedsStruct
		*singleConfig[sharedSections]
	}

	for name, constructor := range map[string]any{
		"nil":                                        nil,
		"not a func":                                 singleConfig[noSections]{},
		"no result":                                  func() {},
		"only an error":                              func() error { return nil },
		"another type":                               func() sharedSections { return sharedSections{} },
		"a map, not the config":                      func() map[string]singleConfig[noSections] { return nil },
		"a struct config and another":                func() (singleConfig[noSections], int) { return singleConfig[noSections]{}, 0 },
		"a map config and two more":                  func() (namedConfig[noSections], int, error) { return nil, 0, nil },
		"a pointer to a struct config":               func() *singleConfig[noSections] { return nil },
		"a pointer to a map config":                  func() *namedConfig[noSections] { return nil },
		"the module's interface":                     func() configSource { return singleConfig[noSections]{} },
		"a struct embedding a struct":                func() embedsStruct { return embedsStruct{} },
		"a struct embedding a map":                   func() embedsMap { return embedsMap{} },
		"a struct embedding a pointer":               func() embedsPointer { return embedsPointer{} },
		"a struct embedding an embedder":             func() embedsAnEmbedder { return embedsAnEmbedder{} },
		"a struct embedding a wrapper and a pointer": func() embedsWrapperAndPointer { return embedsWrapperAndPointer{} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := failing(provideConfig(constructor)).Err()

			require.ErrorIs(t, err, fxwiring.ErrInvalidBuild)
			assert.EqualError(
				t,
				err,
				fmt.Sprintf("invalid build: test: config constructor is %v, not a func returning "+
					"a test.Config itself, optionally followed by an error", reflect.TypeOf(constructor)),
			)
		})
	}
}

func TestConfigErrorNamesThePackageOfAModuleBelowARoot(t *testing.T) {
	t.Parallel()

	err := failing(fxwiring.For("telemetry/trace").ProvideConfig(nil, configSource.sectionsType)).Err()

	assert.EqualError(t, err, "invalid build: telemetry/trace: config constructor is <nil>, not a func returning a "+
		"trace.Config itself, optionally followed by an error")
}

func TestConfigWhoseSectionsAreNotAStructFailsStartup(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		constructor any
		sections    string
	}{
		"a struct over a map": {
			func() singleConfig[map[string]redisSection] { return singleConfig[map[string]redisSection]{} },
			"map[string]fxwiring_test.redisSection",
		},
		"a map over a map": {
			func() namedConfig[map[string]redisSection] { return nil },
			"map[string]fxwiring_test.redisSection",
		},
		"a struct over a pointer": {
			func() singleConfig[*sharedSections] { return singleConfig[*sharedSections]{} },
			"*fxwiring_test.sharedSections",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := failing(provideConfig(tc.constructor)).Err()

			require.ErrorIs(t, err, fxwiring.ErrInvalidBuild)
			assert.EqualError(
				t,
				err,
				fmt.Sprintf("invalid build: test: config constructor returns %v, whose sections %s "+
					"aren't a struct", reflect.TypeOf(tc.constructor).Out(0), tc.sections),
			)
		})
	}
}

func TestConfigWhoseInputIsMissingFailsStartup(t *testing.T) {
	t.Parallel()

	type loaded struct{ Lock singleConfig[noSections] }

	// A module takes its config as an optional input, and fx takes one whose constructor can't be called for one that
	// was never given.
	err := failing(
		wiring.Module(fx.Invoke(func(configParams) {})),
		provideConfig(func(c loaded) singleConfig[noSections] { return c.Lock }),
	).Err()

	require.Error(t, err)
	assert.ErrorContains(t, err, "missing type: fxwiring_test.loaded")
}

func TestConfigConstructorsErrorFailsStartup(t *testing.T) {
	t.Parallel()

	err := failing(provideConfig(func() (singleConfig[noSections], error) {
		return singleConfig[noSections]{}, assert.AnError
	})).Err()

	require.ErrorIs(t, err, assert.AnError)
}

func TestConfigGivenTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	single := func() singleConfig[noSections] { return singleConfig[noSections]{} }

	err := failing(provideConfig(single), provideConfig(single)).Err()

	assert.ErrorContains(t, err, `configSource[name="test:config::provided"]`)
}
