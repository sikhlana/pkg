package fxwiring_test

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// errDuplicateStore is the test module's sentinel for a store registered twice.
var errDuplicateStore = errors.New("duplicate store")

// stores registers what the test module's instances run on.
var stores = fxwiring.FactoriesOf[store](wiring, "store", errDuplicateStore)

// store is what an instance runs on.
type store interface{ Location() string }

// redisStore is a store, recording what its factory was given.
type redisStore struct {
	name    string
	section redisSection
	dep     *dep
}

func (s *redisStore) Location() string { return "redis" }

// diskStore is another store, built from a section of another type.
type diskStore struct {
	name    string
	section diskSection
}

func (s *diskStore) Location() string { return "disk" }

type redisSection struct{ Addr string }

type diskSection struct{ Path string }

// newRedis returns redis's factory, which needs a dependency the graph supplies.
func newRedis(d *dep) func(string, redisSection) *redisStore {
	return func(name string, section redisSection) *redisStore {
		return &redisStore{name: name, section: section, dep: d}
	}
}

func newDisk() func(string, diskSection) (store, error) {
	return func(name string, section diskSection) (store, error) {
		return &diskStore{name: name, section: section}, nil
	}
}

// entry is an instance's operator config: the store it's on, and the app's sections.
type entry[S any] struct {
	Store    string
	Sections S
}

// built is what the test module provides: each instance's store.
type built map[string]store

// singleStores registers what the test module runs on when it's one an app has one instance of.
var singleStores = stores.Unnamed()

// newSingleRedis returns redis's factory for a module with one instance.
func newSingleRedis(d *dep) func(redisSection) *redisStore {
	return func(section redisSection) *redisStore { return &redisStore{section: section, dep: d} }
}

func newSingleDisk() func(diskSection) (store, error) {
	return func(section diskSection) (store, error) { return &diskStore{section: section}, nil }
}

type storesParams struct {
	fx.In

	Registered []fxwiring.Factory[store] `group:"test:store::registered"`
}

// storesOver wires the test module as its Module would: it collects the registered stores, checks the app's sections
// against them, and builds an instance per entry of config.
func storesOver[S any](config map[string]entry[S]) fx.Option {
	return wiring.Module(
		fx.Provide(func(p storesParams) (built, error) {
			var zero S

			registered, err := stores.Index(p.Registered, fxwiring.SectionsOf(zero, keyOf))
			if err != nil {
				return nil, err
			}

			b := built{}

			for name, e := range config {
				b[name], err = registered[e.Store].Build(name, fxwiring.SectionsOf(e.Sections, keyOf))
				if err != nil {
					return nil, err
				}
			}

			return b, nil
		}),
		fx.Invoke(func(built) {}),
	)
}

type singleParams struct {
	fx.In

	Stores storesParams
	Config configParams
}

// singleStore wires the test module as the Module of one an app has one instance of would be: it provides the store the
// app's singleConfig[S] picks, or an empty one's when the app gives none.
func singleStore[S any]() fx.Option {
	return wiring.Module(fx.Provide(func(p singleParams) (store, error) {
		config, _ := p.Config.Config.(singleConfig[S])
		sections := fxwiring.SectionsOf(config.Stores, keyOf)

		registered, err := singleStores.Index(p.Stores.Registered, sections)
		if err != nil {
			return nil, err
		}

		name, err := wiring.Choose("store", "test.store", config.Store, slices.Collect(maps.Keys(registered)))
		if err != nil {
			return nil, err
		}

		return registered[name].Build("", sections)
	}))
}

// storeBuilt returns the store an app built from opts provides.
func storeBuilt(t *testing.T, opts ...fx.Option) store {
	t.Helper()

	var got store

	app := fxtest.New(t, append(opts, fx.Populate(&got))...)
	app.RequireStart()
	app.RequireStop()

	return got
}

// keyOf reads a field's key from its mapstructure tag, as configvalidator.KeySegment does.
func keyOf(f reflect.StructField) (string, bool) {
	name, options, _ := strings.Cut(f.Tag.Get("mapstructure"), ",")
	squash := slices.Contains(strings.Split(options, ","), "squash")

	switch {
	case name == "-":
		return "", false
	case squash && (f.IsExported() || f.Anonymous):
		return "", true
	case !f.IsExported():
		return "", false
	case name == "":
		return f.Name, true
	default:
		return name, true
	}
}

// collected returns the factories opts register, as the test module's collector gets them.
func collected(t *testing.T, opts ...fx.Option) []fxwiring.Factory[store] {
	t.Helper()

	var registered []fxwiring.Factory[store]

	app := fxtest.New(t, append(opts, fx.Invoke(func(p storesParams) { registered = p.Registered }))...)
	app.RequireStart()
	app.RequireStop()

	return registered
}

// sharedSections is a struct of sections an app squashes into its own.
type sharedSections struct {
	Redis redisSection `mapstructure:"redis"`
}

// SharedSections is one an app squashes through a pointer, which mapstructure can only set when it's exported.
type SharedSections struct {
	Redis redisSection `mapstructure:"redis"`
}

func TestInstancesAreBuiltByTheFactoryTheyResolveTo(t *testing.T) {
	t.Parallel()

	type sections struct {
		Redis redisSection `mapstructure:"redis"`
		Disk  diskSection  `mapstructure:"disk"`
	}

	d := &dep{id: "shared"}

	var got built

	app := fxtest.New(t,
		fx.Supply(d),
		stores.Provide("redis", newRedis),
		stores.Provide("disk", newDisk),
		storesOver(map[string]entry[sections]{
			"a": {Store: "redis", Sections: sections{Redis: redisSection{"a:6379"}, Disk: diskSection{"/a"}}},
			"b": {Store: "redis", Sections: sections{Redis: redisSection{"b:6379"}}},
			"c": {Store: "disk", Sections: sections{Redis: redisSection{"c:6379"}, Disk: diskSection{"/c"}}},
		}),
		fx.Populate(&got),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, built{
		"a": &redisStore{name: "a", section: redisSection{"a:6379"}, dep: d},
		"b": &redisStore{name: "b", section: redisSection{"b:6379"}, dep: d},
		"c": &diskStore{name: "c", section: diskSection{"/c"}},
	}, got)
}

func TestFactoryConstructorTakesItsAnnotatedInputs(t *testing.T) {
	t.Parallel()

	depTag := wiring.NameTag("dep", "redis")
	d := &dep{id: "tagged"}

	registered := collected(t,
		fx.Supply(fx.Annotate(d, fx.ResultTags(depTag))),
		stores.Provide("redis", newRedis, fx.ParamTags(depTag)),
	)
	require.Len(t, registered, 1)

	s, err := registered[0].Build("a", nil)

	require.NoError(t, err)
	assert.Equal(t, &redisStore{name: "a", dep: d}, s)
}

func TestFactoryConstructorMayBeVariadic(t *testing.T) {
	t.Parallel()

	d := &dep{id: "shared"}

	// fx calls the constructor, and takes a variadic one; only the factory is called with one value per parameter.
	registered := collected(t,
		fx.Supply([]*dep{d}),
		stores.Provide("redis", func(deps ...*dep) func(string, redisSection) *redisStore { return newRedis(deps[0]) }),
	)
	require.Len(t, registered, 1)

	s, err := registered[0].Build("a", nil)

	require.NoError(t, err)
	assert.Equal(t, &redisStore{name: "a", dep: d}, s)
}

func TestFactoryAnnotationsCannotTagTheResult(t *testing.T) {
	t.Parallel()

	app := failing(
		stores.Provide("disk", newDisk, fx.ResultTags(`name:"mine"`)),
		storesOver(map[string]entry[struct{}]{}),
	)

	require.ErrorContains(t, app.Err(), "cannot apply more than one line of ResultTags")
}

func TestFactoryConstructorOfAnotherShapeFailsStartup(t *testing.T) {
	t.Parallel()

	constructors := map[string]struct {
		constructor any
		got         string
	}{
		"nil":                      {nil, "<nil>"},
		"not a func":               {diskSection{}, "fxwiring_test.diskSection"},
		"no result":                {func() {}, "func()"},
		"only an error":            {func() error { return nil }, "func() error"},
		"the instance, no factory": {func() store { return nil }, "func() fxwiring_test.store"},
		"a factory and another": {
			func() (func(string, diskSection) store, int) { return nil, 0 },
			"func() (func(string, fxwiring_test.diskSection) fxwiring_test.store, int)",
		},
		"a variadic factory": {
			func() func(string, ...diskSection) store { return nil },
			"func() func(string, ...fxwiring_test.diskSection) fxwiring_test.store",
		},
		"a factory with no section": {
			func() func(string) store { return nil },
			"func() func(string) fxwiring_test.store",
		},
		"a factory with no name": {
			func() func(diskSection, string) store { return nil },
			"func() func(fxwiring_test.diskSection, string) fxwiring_test.store",
		},
		"a factory with more inputs": {
			func() func(string, diskSection, *dep) store { return nil },
			"func() func(string, fxwiring_test.diskSection, *fxwiring_test.dep) fxwiring_test.store",
		},
		"a factory of another type": {
			func() func(string, diskSection) *dep { return nil },
			"func() func(string, fxwiring_test.diskSection) *fxwiring_test.dep",
		},
		"a factory of an error": {
			func() func(string, diskSection) error { return nil },
			"func() func(string, fxwiring_test.diskSection) error",
		},
		"a factory of two stores": {
			func() func(string, diskSection) (store, store) { return nil },
			"func() func(string, fxwiring_test.diskSection) (fxwiring_test.store, fxwiring_test.store)",
		},
	}

	for name, tc := range constructors {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := failing(stores.Provide("disk", tc.constructor), storesOver(map[string]entry[struct{}]{}))

			require.ErrorIs(t, app.Err(), fxwiring.ErrInvalidBuild)
			assert.EqualError(t, app.Err(), `invalid build: test: store "disk": constructor is `+tc.got+", not a func "+
				"returning a factory, optionally followed by an error, that takes an instance's name and section and "+
				"returns a fxwiring_test.store, optionally followed by an error")
		})
	}
}

func TestUnnamedFactoryTakesItsSectionAlone(t *testing.T) {
	t.Parallel()

	type sections struct {
		Redis redisSection `mapstructure:"redis"`
		Disk  diskSection  `mapstructure:"disk"`
	}

	d := &dep{id: "shared"}
	given := sections{Redis: redisSection{"a:6379"}, Disk: diskSection{"/a"}}

	for picked, want := range map[string]store{
		"redis": &redisStore{section: given.Redis, dep: d},
		"disk":  &diskStore{section: given.Disk},
	} {
		t.Run(picked, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, want, storeBuilt(t,
				fx.Supply(d),
				singleStores.Provide("redis", newSingleRedis),
				singleStores.Provide("disk", newSingleDisk),
				singleStore[sections](),
				provideConfig(func() singleConfig[sections] {
					return singleConfig[sections]{Store: picked, Stores: given}
				}),
			))
		})
	}
}

func TestUnnamedFactoryWithNoSectionGetsAZeroOne(t *testing.T) {
	t.Parallel()

	assert.Equal(t, &diskStore{}, storeBuilt(t,
		singleStores.Provide("disk", newSingleDisk),
		singleStore[noSections](),
		provideConfig(func() singleConfig[noSections] { return singleConfig[noSections]{Store: "disk"} }),
	))
}

func TestUnnamedFactorysErrorComesBackUnwrapped(t *testing.T) {
	t.Parallel()

	registered := collected(t, singleStores.Provide("disk", func() func(diskSection) (store, error) {
		return func(diskSection) (store, error) { return &diskStore{}, assert.AnError }
	}))
	require.Len(t, registered, 1)

	s, err := registered[0].Build("", nil)

	assert.Same(t, assert.AnError, err)
	assert.Nil(t, s)
}

func TestUnnamedFactoriesCheckTheAppsSections(t *testing.T) {
	t.Parallel()

	type sections struct {
		Redis redisSection `mapstructure:"redis"`
		Disk  redisSection `mapstructure:"disk"`
	}

	registered := collected(t, singleStores.Provide("disk", newSingleDisk))

	_, err := singleStores.Index(registered, fxwiring.SectionsOf(sections{}, keyOf))

	require.ErrorIs(t, err, fxwiring.ErrUndeclared)
	require.ErrorIs(t, err, fxwiring.ErrInvalidBuild)
	assert.EqualError(t, err, "undeclared name: test: store section redis, field Redis, names no registered store; "+
		"registered: disk\ninvalid build: test: store section disk, field Disk, is fxwiring_test.redisSection, but "+
		"store disk takes fxwiring_test.diskSection")
}

func TestUnnamedFactoryConstructorOfAnotherShapeFailsStartup(t *testing.T) {
	t.Parallel()

	for name, constructor := range map[string]any{
		"nil":                      nil,
		"the instance, no factory": func() store { return nil },
		"a name and a section":     newDisk,
		"a factory of no inputs":   func() func() store { return nil },
		"a section and another":    func() func(diskSection, *dep) store { return nil },
		"a variadic factory":       func() func(...diskSection) store { return nil },
		"a factory of another":     func() func(diskSection) *dep { return nil },
		"a factory of an error":    func() func(diskSection) error { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := failing(singleStores.Provide("disk", constructor)).Err()

			require.ErrorIs(t, err, fxwiring.ErrInvalidBuild)
			assert.EqualError(t, err, fmt.Sprintf(`invalid build: test: store "disk": constructor is %v, not a func `+
				"returning a factory, optionally followed by an error, that takes a section and no name and returns a "+
				"fxwiring_test.store, optionally followed by an error", reflect.TypeOf(constructor)))
		})
	}
}

func TestFactoryWithAnInvalidNameFailsStartup(t *testing.T) {
	t.Parallel()

	app := failing(stores.Provide("Redis", newRedis))

	require.ErrorIs(t, app.Err(), fxwiring.ErrInvalidName)
	assert.EqualError(t, app.Err(), `invalid name: test: "Redis"`)
}

func TestFactoryRegisteredTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	app := failing(
		stores.Provide("redis", newDisk),
		stores.Provide("disk", newDisk),
		stores.Provide("redis", newDisk),
		storesOver(map[string]entry[struct{}]{}),
	)

	require.ErrorIs(t, app.Err(), errDuplicateStore)
	assert.ErrorContains(t, app.Err(), `duplicate store: "redis"`)
}

func TestIndexNamesTheFirstDuplicateInSortedOrder(t *testing.T) {
	t.Parallel()

	redis := collected(t, stores.Provide("redis", newDisk))[0]
	disk := collected(t, stores.Provide("disk", newDisk))[0]

	_, err := stores.Index([]fxwiring.Factory[store]{redis, redis, disk, disk}, nil)

	assert.EqualError(t, err, `duplicate store: "disk"`)
}

func TestFactoryConstructorsErrorFailsStartup(t *testing.T) {
	t.Parallel()

	errConstructor := errors.New("no redis here")

	app := failing(
		stores.Provide("redis", func() (func(string, redisSection) store, error) { return nil, errConstructor }),
		storesOver(map[string]entry[struct{}]{}),
	)

	require.ErrorIs(t, app.Err(), errConstructor)
}

func TestFactorysErrorComesBackUnwrapped(t *testing.T) {
	t.Parallel()

	errFactory := errors.New("bad section")

	registered := collected(t, stores.Provide("disk", func() func(string, diskSection) (store, error) {
		return func(string, diskSection) (store, error) { return &diskStore{}, errFactory }
	}))
	require.Len(t, registered, 1)

	s, err := registered[0].Build("a", nil)

	assert.Same(t, errFactory, err, "the module words it, and configvalidator can't re-key an error wrapped here")
	assert.Nil(t, s)
}

func TestFactoriesOfAConcreteType(t *testing.T) {
	t.Parallel()

	disks := fxwiring.FactoriesOf[*diskStore](fxwiring.For("disks"), "disk", errDuplicateStore)

	var got *diskStore

	app := fxtest.New(t,
		disks.Provide("local", func() func(string, diskSection) *diskStore {
			return func(name string, section diskSection) *diskStore { return &diskStore{name: name, section: section} }
		}),
		fx.Invoke(fx.Annotate(func(registered []fxwiring.Factory[*diskStore]) error {
			var err error

			got, err = registered[0].Build("a", nil)

			return err
		}, fx.ParamTags(`group:"disks:disk::registered"`))),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, &diskStore{name: "a"}, got)
}

func TestFactoriesAreKeptPerNounAndModule(t *testing.T) {
	t.Parallel()

	replicas := fxwiring.FactoriesOf[store](wiring, "replica", errDuplicateStore)
	others := fxwiring.FactoriesOf[store](fxwiring.For("other"), "store", errDuplicateStore)

	registered := collected(t,
		stores.Provide("disk", newDisk),
		replicas.Provide("disk", newDisk),
		others.Provide("disk", newDisk),
	)

	assert.Len(t, registered, 1)
}

func TestFactoriesOfPanicsOnAnInvalidNoun(t *testing.T) {
	t.Parallel()

	assert.PanicsWithValue(t, `fxwiring: FactoriesOf: invalid kind "Store"`, func() {
		fxwiring.FactoriesOf[store](wiring, "Store", errDuplicateStore)
	})
}

func TestSquashedSectionsReachTheirFactory(t *testing.T) {
	t.Parallel()

	type embedded struct {
		sharedSections `mapstructure:",squash"`

		Disk diskSection `mapstructure:"disk"`
	}

	type embeddedPointer struct {
		*SharedSections `mapstructure:",squash"`
	}

	type field struct {
		Shared sharedSections `mapstructure:",squash"`
	}

	redis := redisSection{Addr: "a:6379"}

	t.Run("an embedded struct", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, redis, redisSectionGiven(t, embedded{sharedSections: sharedSections{redis}}))
	})

	t.Run("an embedded pointer", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, redis, redisSectionGiven(t, embeddedPointer{&SharedSections{redis}}))
	})

	t.Run("an embedded pointer left nil", func(t *testing.T) {
		t.Parallel()

		assert.Zero(t, redisSectionGiven(t, embeddedPointer{}))
	})

	t.Run("a field", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, redis, redisSectionGiven(t, field{Shared: sharedSections{redis}}))
	})
}

// redisSectionGiven returns the section redis's factory gets for an instance with sections.
func redisSectionGiven[S any](t *testing.T, sections S) redisSection {
	t.Helper()

	var got built

	app := fxtest.New(t,
		fx.Supply(&dep{}),
		stores.Provide("redis", newRedis),
		stores.Provide("disk", newDisk),
		storesOver(map[string]entry[S]{"a": {Store: "redis", Sections: sections}}),
		fx.Populate(&got),
	)
	app.RequireStart()
	app.RequireStop()

	s, ok := got["a"].(*redisStore)
	require.True(t, ok)

	return s.section
}

func TestSectionKeysMatchIgnoringCase(t *testing.T) {
	t.Parallel()

	redis := redisSection{Addr: "a:6379"}

	// mapstructure matches a key to a field whatever the case of its tag or name.
	assert.Equal(t, redis, redisSectionGiven(t, struct{ Redis redisSection }{redis}))
	assert.Equal(t, redis, redisSectionGiven(t, struct {
		Section redisSection `mapstructure:"REDIS"`
	}{redis}))
}

func TestFieldsWithNoKeyAreNoSections(t *testing.T) {
	t.Parallel()

	sections := struct {
		Redis   redisSection `mapstructure:"redis"`
		Comment string       `mapstructure:"-"`
		private string
	}{Redis: redisSection{Addr: "a:6379"}, Comment: "c", private: "p"}

	assert.Equal(t, redisSection{Addr: "a:6379"}, redisSectionGiven(t, sections))
}

func TestSectionsNothingTakesFailStartup(t *testing.T) {
	t.Parallel()

	type sections struct {
		*SharedSections `mapstructure:",squash"`

		Disk diskSection `mapstructure:"disk"`
		Tape diskSection
	}

	app := failing(
		stores.Provide("disk", newDisk),
		stores.Provide("cloud", newDisk),
		storesOver(map[string]entry[sections]{}),
	)

	require.ErrorIs(t, app.Err(), fxwiring.ErrUndeclared)
	assert.ErrorContains(t, app.Err(), "undeclared name: test: store section redis, field SharedSections.Redis, "+
		"names no registered store; registered: cloud, disk\n"+
		"undeclared name: test: store section tape, field Tape, names no registered store; registered: cloud, disk")
}

func TestSectionWithNothingRegisteredFailsStartup(t *testing.T) {
	t.Parallel()

	app := failing(storesOver(map[string]entry[sharedSections]{}))

	require.ErrorIs(t, app.Err(), fxwiring.ErrUndeclared)
	assert.ErrorContains(t, app.Err(), "field Redis, names no registered store; none registered")
}

func TestSectionOfAnotherTypeFailsStartup(t *testing.T) {
	t.Parallel()

	type sections struct {
		Disk redisSection `mapstructure:"disk"`
	}

	app := failing(stores.Provide("disk", newDisk), storesOver(map[string]entry[sections]{}))

	require.ErrorIs(t, app.Err(), fxwiring.ErrInvalidBuild)
	assert.ErrorContains(t, app.Err(), "invalid build: test: store section disk, field Disk, is "+
		"fxwiring_test.redisSection, but store disk takes fxwiring_test.diskSection")
}

func TestFactoryWithNoSectionGetsAZeroOne(t *testing.T) {
	t.Parallel()

	assert.Zero(t, redisSectionGiven(t, struct {
		Disk diskSection `mapstructure:"disk"`
	}{diskSection{Path: "/a"}}))
}

func TestIndexLeavesRegisteredAsGiven(t *testing.T) {
	t.Parallel()

	registered := collected(t, stores.Provide("redis", newDisk), stores.Provide("disk", newDisk))
	given := append([]fxwiring.Factory[store]{}, registered...)

	byName, err := stores.Index(registered, nil)

	require.NoError(t, err)
	assert.Equal(t, given, registered)
	assert.Equal(t, "registered: disk, redis", stores.List(byName))
}

func TestListWithNothingRegistered(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "none registered", stores.List(nil))
}

func TestSectionsOfPanicsOnAnythingButAStruct(t *testing.T) {
	t.Parallel()

	assert.PanicsWithValue(t, "fxwiring: SectionsOf: <nil> is not a struct", func() {
		fxwiring.SectionsOf(nil, keyOf)
	})
	assert.PanicsWithValue(t, "fxwiring: SectionsOf: *fxwiring_test.sharedSections is not a struct", func() {
		fxwiring.SectionsOf(&sharedSections{}, keyOf)
	})
}
