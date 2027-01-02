package cache_test

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/cache"
)

// storeStores is the store sections of an app listing a redis-like store and a tiered-like one besides memory.
type storeStores struct {
	Redis  redisSection  `mapstructure:"redis"  validate:"-"`
	Tiered tieredSection `mapstructure:"tiered" validate:"-"`
}

// recordingStore returns a store constructor whose factory builds a fresh Memory per instance, recording each instance
// and section it's given into built, and the stores it built into stores, by instance.
func recordingStore[T any](built map[string]T, stores map[string]*cache.Memory) func() func(string, T) cache.Store {
	return func() func(string, T) cache.Store {
		return func(name string, section T) cache.Store {
			built[name] = section
			stores[name] = cache.NewMemory(cache.MemoryConfig{})

			return stores[name]
		}
	}
}

func TestModuleWithoutAStoreFailsStartup(t *testing.T) {
	t.Parallel()

	err := appErr(cache.Module, cache.ProvideInstance("sessions"))

	require.ErrorIs(t, err, cache.ErrNothingDeclared)
	assert.Contains(t, err.Error(), "cache")
	assert.Contains(t, err.Error(), "cache.sessions.store")
}

func TestModuleDiscardOnlyWhenListed(t *testing.T) {
	t.Parallel()

	err := appErr(cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"),
		provideConfig(cache.Config[noStores]{"sessions": {Store: "discard"}}))

	require.ErrorIs(t, err, cache.ErrUndeclared)
	assert.Contains(t, err.Error(), "cache.sessions.store")
	assert.Contains(t, err.Error(), "declared: memory")
}

func TestModuleStoreRegisteredTwice(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))

	err := appErr(cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"),
		cache.ProvideStore("redis", fixed(store)), cache.ProvidePinnedStore("redis", fixed(store)))

	require.ErrorIs(t, err, cache.ErrDuplicateStore)
	assert.Contains(t, err.Error(), `"redis"`)
}

func TestModuleTwoInstancesOverOneStoreKeepApart(t *testing.T) {
	t.Parallel()

	var c, limiter *cache.Cache

	startApp(t, cache.Module, cache.ProvideMemory(),
		cache.ProvideInstance("sessions"), cache.ProvideInstance("limiter"),
		populateNamed("sessions", &c), populateNamed("limiter", &limiter))

	require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))

	_, found, err := limiter.Get[string](t.Context(), "k")
	require.NoError(t, err)
	assert.False(t, found, "the cache over limiter doesn't read sessions' values")
}

func TestModuleInstanceNameWithACapital(t *testing.T) {
	t.Parallel()

	err := appErr(cache.Module, cache.ProvideMemory(), cache.ProvideInstance("Sessions"))

	require.ErrorIs(t, err, cache.ErrInvalidName)
	assert.Contains(t, err.Error(), "cache")
	assert.Contains(t, err.Error(), `"Sessions"`)
}

func TestModuleStoreAndPinNamesFollowTheRule(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))

	require.ErrorIs(t, appErr(cache.Module, cache.ProvideStore("Redis", fixed(store))), cache.ErrInvalidName)
	require.ErrorIs(t, appErr(cache.Module, cache.ProvideMemory(),
		cache.ProvideInstance("hot", cache.PinStore("tiered.l1"))), cache.ErrInvalidName)
}

func TestModuleInstanceDeclaredTwice(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))

	err := appErr(cache.Module, cache.ProvideMemory(), cache.ProvidePinnedStore("tiered", fixed(store)),
		cache.ProvideInstance("sessions"), cache.ProvideInstance("sessions", cache.PinStore("tiered")))

	require.ErrorIs(t, err, cache.ErrDuplicateInstance)
	assert.Contains(t, err.Error(), `"sessions"`)
}

func TestModuleUnknownInstanceKeyFailsBeforeAnythingOpens(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t)) // Any call fails the test: nothing opens.

	err := appErr(cache.Module, cache.ProvideStore("mock", fixed(store)),
		cache.ProvideInstance("sessions"), cache.ProvideInstance("limiter"),
		provideConfig(cache.Config[noStores]{"sesions": {}}),
		asking("sessions"))

	require.ErrorIs(t, err, cache.ErrUndeclared)
	assert.Contains(t, err.Error(), "cache.sesions")
	assert.Contains(t, err.Error(), "declared: limiter, sessions")
}

func TestModuleInstanceWithNoEntryUsesItsStoresDefaults(t *testing.T) {
	t.Parallel()

	var c *cache.Cache

	startApp(t, cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"), populateNamed("sessions", &c))

	require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))

	v, found, err := c.Get[string](t.Context(), "k")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "v", v)
}

func TestModuleOneStoreNeedsNoChoice(t *testing.T) {
	t.Parallel()

	var caches *cache.Caches

	startApp(t, cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"),
		provideConfig(cache.Config[noStores]{"sessions": {}}), fx.Populate(&caches))

	assert.True(t, cache.OnMemory(cache.StoreOf(caches, "sessions")), "kept in the process's memory")
}

func TestModuleSeveralStoresNeedAChoice(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))

	err := appErr(cache.Module, cache.ProvideMemory(), cache.ProvideStore("redis", fixed(store)),
		cache.ProvideInstance("sessions"))

	require.ErrorIs(t, err, cache.ErrChoiceRequired)
	assert.Contains(t, err.Error(), "cache.sessions.store")
	assert.Contains(t, err.Error(), "declared: memory, redis")
}

func TestModuleStoreNotListedFailsStartup(t *testing.T) {
	t.Parallel()

	err := appErr(cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"),
		provideConfig(cache.Config[noStores]{"sessions": {Store: "redis"}}))

	require.ErrorIs(t, err, cache.ErrUndeclared)
	assert.Contains(t, err.Error(), "cache.sessions.store")
	assert.Contains(t, err.Error(), "declared: memory")
}

func TestModuleUnusedInstanceStillResolves(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t)) // Any call fails the test: nothing opens.

	err := appErr(cache.Module, cache.ProvideMemory(), cache.ProvideStore("redis", fixed(store)),
		cache.ProvideInstance("sessions"), cache.ProvideInstance("unused"),
		provideConfig(cache.Config[noStores]{"sessions": {Store: "memory"}}))

	require.ErrorIs(t, err, cache.ErrChoiceRequired)
	assert.Contains(t, err.Error(), "cache.unused.store")
}

func TestModulePinnedOnlyStoreIsNotAChoice(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))

	var caches *cache.Caches

	startApp(t, cache.Module, cache.ProvideMemory(), cache.ProvidePinnedStore("tiered", fixed(store)),
		cache.ProvideInstance("limiter"), fx.Populate(&caches))

	assert.True(t, cache.OnMemory(cache.StoreOf(caches, "limiter")), "limiter resolves to memory")
}

func TestModulePinnedInstanceNeedsNoStoreKey(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	tiered, redis := NewMockStore(ctrl), NewMockStore(ctrl)

	tiered.EXPECT().Open(gomock.Any()).Return(nil)
	tiered.EXPECT().Close(gomock.Any()).Return(nil)

	for _, given := range []string{"", "tiered"} {
		var c *cache.Cache

		app := fxtest.New(t, cache.Module, cache.ProvideMemory(), cache.ProvideStore("redis", fixed(redis)),
			cache.ProvidePinnedStore("tiered", fixed(tiered)),
			cache.ProvideInstance("hot", cache.PinStore("tiered")),
			provideConfig(cache.Config[noStores]{"hot": {Store: given}}),
			populateNamed("hot", &c))

		if given == "" {
			app.RequireStart()
			app.RequireStop()
		}

		require.NoError(t, app.Err(), given)
	}
}

func TestModulePinnedInstanceGivenAnotherStore(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)

	err := appErr(cache.Module, cache.ProvideStore("redis", fixed(NewMockStore(ctrl))),
		cache.ProvidePinnedStore("tiered", fixed(NewMockStore(ctrl))),
		cache.ProvideInstance("hot", cache.PinStore("tiered")),
		provideConfig(cache.Config[noStores]{"hot": {Store: "redis"}}))

	require.ErrorIs(t, err, cache.ErrPinnedStore)
	assert.Contains(t, err.Error(), `"hot"`)
	assert.Contains(t, err.Error(), `"redis"`)
	assert.Contains(t, err.Error(), `"tiered"`)
}

func TestModulePinnedToAnUnregisteredStore(t *testing.T) {
	t.Parallel()

	err := appErr(cache.Module, cache.ProvideMemory(), cache.ProvideInstance("hot", cache.PinStore("tiered")))

	require.ErrorIs(t, err, cache.ErrUndeclared)
	assert.Contains(t, err.Error(), `"tiered"`)
	assert.Contains(t, err.Error(), "registered: memory")
}

func TestModuleEveryInstanceIsBuiltAtStartup(t *testing.T) {
	t.Parallel()

	built := map[string]struct{}{}
	stores := map[string]*cache.Memory{}

	startApp(t, cache.Module, cache.ProvideStore("plain", recordingStore(built, stores)),
		cache.ProvideInstance("sessions"), cache.ProvideInstance("dormant"))

	assert.Equal(t, map[string]struct{}{"sessions": {}, "dormant": {}}, built, "unused instances are built too")
}

func TestModuleFailureBuildingAnUnusedInstanceFailsStartup(t *testing.T) {
	t.Parallel()

	errBuild := errors.New("no such cluster")
	store := NewMockStore(gomock.NewController(t)) // Any call fails the test: nothing opens.

	err := appErr(cache.Module,
		cache.ProvideStore("flaky", func() func(string, struct{}) (cache.Store, error) {
			return func(name string, _ struct{}) (cache.Store, error) {
				if name == "unused" {
					return nil, errBuild
				}

				return store, nil
			}
		}),
		cache.ProvideInstance("sessions"), cache.ProvideInstance("unused"),
		asking("sessions"))

	require.ErrorIs(t, err, errBuild)
	assert.Contains(t, err.Error(), "unused")
}

func TestModuleStoreConstructorOfAnotherShape(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))

	for name, constructor := range map[string]any{
		"a store, not a factory":      func() cache.Store { return store },
		"a factory taking no section": func() func(string) cache.Store { return nil },
		"not a func":                  store,
	} {
		err := appErr(cache.Module, cache.ProvideStore("odd", constructor))

		require.ErrorIs(t, err, cache.ErrInvalidBuild, name)
	}
}

func TestModuleUnchosenIncompleteSectionFailsNothing(t *testing.T) {
	t.Parallel()

	redisBuilt := map[string]redisSection{}

	var c *cache.Cache

	startApp(t, cache.Module, cache.ProvideMemory(),
		cache.ProvideStore("redis", recordingStore(redisBuilt, map[string]*cache.Memory{})),
		cache.ProvideInstance("sessions"),
		provideConfig(cache.Config[struct {
			Redis redisSection `mapstructure:"redis" validate:"-"`
		}]{"sessions": {Store: "memory"}}),
		populateNamed("sessions", &c))

	require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))
	assert.Empty(t, redisBuilt, "no redis store is built for sessions")
}

func TestModuleEnvironmentsDifferByStoreAlone(t *testing.T) {
	t.Parallel()

	type stores struct {
		Redis redisSection `mapstructure:"redis" validate:"-"`
	}

	for _, store := range []string{"memory", "redis"} {
		t.Run(store, func(t *testing.T) {
			t.Parallel()

			redisBuilt, redisStores := map[string]redisSection{}, map[string]*cache.Memory{}

			var c *cache.Cache

			startApp(t, cache.Module, cache.ProvideMemory(),
				cache.ProvideStore("redis", recordingStore(redisBuilt, redisStores)),
				cache.ProvideInstance("sessions"),
				provideConfig(cache.Config[stores]{"sessions": {
					Store:  store,
					Stores: stores{Redis: redisSection{KeyPrefix: "app"}},
				}}),
				populateNamed("sessions", &c))

			require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))

			if store == "memory" {
				assert.Empty(t, redisStores, "the value stays in the process")

				return
			}

			assert.Equal(t, map[string]redisSection{"sessions": {KeyPrefix: "app"}}, redisBuilt)

			value, _, err := redisStores["sessions"].Get(t.Context(), "k")
			require.NoError(t, err)
			assert.Equal(t, `"v"`, string(value), "the value is in the redis store")
		})
	}
}

func TestModuleSectionForNoRegisteredStore(t *testing.T) {
	t.Parallel()

	err := appErr(cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"),
		provideConfig(cache.Config[storeStores]{}))

	require.ErrorIs(t, err, cache.ErrUndeclared)
	assert.Contains(t, err.Error(), "store section redis, field Redis")
	assert.Contains(t, err.Error(), "registered: memory")
}

func TestModuleSectionOfTheWrongType(t *testing.T) {
	t.Parallel()

	type wrong struct {
		Redis tieredSection `mapstructure:"redis" validate:"-"`
	}

	err := appErr(cache.Module,
		cache.ProvideStore("redis", recordingStore(map[string]redisSection{}, map[string]*cache.Memory{})),
		cache.ProvideInstance("sessions"),
		provideConfig(cache.Config[wrong]{}))

	require.ErrorIs(t, err, cache.ErrInvalidBuild)
	assert.Contains(t, err.Error(), "cache_test.tieredSection")
	assert.Contains(t, err.Error(), "cache_test.redisSection")
}

func TestModuleUntaggedSectionFieldMatchesItsStoreIgnoringCase(t *testing.T) {
	t.Parallel()

	type untagged struct {
		Redis redisSection `validate:"-"`
	}

	built := map[string]redisSection{}

	startApp(t, cache.Module, cache.ProvideMemory(),
		cache.ProvideStore("redis", recordingStore(built, map[string]*cache.Memory{})),
		cache.ProvideInstance("sessions"),
		provideConfig(cache.Config[untagged]{
			"sessions": {Store: "redis", Stores: untagged{Redis: redisSection{KeyPrefix: "app"}}},
		}))

	assert.Equal(t, map[string]redisSection{"sessions": {KeyPrefix: "app"}}, built,
		"the field Redis is the redis store's section, as mapstructure decodes it")
}

// sharedSections is a struct of store sections an app squashes into its own.
type sharedSections struct {
	Redis redisSection `mapstructure:"redis" validate:"-"`
}

func TestModuleEmptyPinFailsStartup(t *testing.T) {
	t.Parallel()

	err := appErr(cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions", cache.PinStore("")))

	require.ErrorIs(t, err, cache.ErrInvalidName)
	assert.Contains(t, err.Error(), `instance "sessions"`)
}

func TestModuleSquashedSectionReachesItsStore(t *testing.T) {
	t.Parallel()

	type squashed struct {
		sharedSections `mapstructure:",squash"`
	}

	built := map[string]redisSection{}

	startApp(t, cache.Module, cache.ProvideMemory(),
		cache.ProvideStore("redis", recordingStore(built, map[string]*cache.Memory{})),
		cache.ProvideInstance("sessions"),
		provideConfig(cache.Config[squashed]{
			"sessions": {Store: "redis", Stores: squashed{sharedSections{Redis: redisSection{KeyPrefix: "app"}}}},
		}))

	assert.Equal(t, map[string]redisSection{"sessions": {KeyPrefix: "app"}}, built,
		"a section reached through a squashed struct is handed to its store")
}

func TestModuleSquashedSectionIsChecked(t *testing.T) {
	t.Parallel()

	type squashed struct {
		sharedSections `mapstructure:",squash"`
	}

	err := appErr(cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"),
		provideConfig(cache.Config[squashed]{}))

	require.ErrorIs(t, err, cache.ErrUndeclared, "redis isn't registered")
	assert.Contains(t, err.Error(), "sharedSections.Redis")
}

func TestModuleStoreWithNoSectionBuildsFromAZeroSection(t *testing.T) {
	t.Parallel()

	built := map[string]redisSection{}

	startApp(t, cache.Module,
		cache.ProvideStore("redis", recordingStore(built, map[string]*cache.Memory{})),
		cache.ProvideInstance("sessions"),
		provideConfig(cache.Config[noStores]{"sessions": {}}))

	assert.Equal(t, map[string]redisSection{"sessions": {}}, built)
}

func TestModuleMemoryIsReservedForCachesOwnStore(t *testing.T) {
	t.Parallel()

	type ownSection struct{ Size int }

	own := func() func(string, ownSection) cache.Store {
		return func(string, ownSection) cache.Store { return cache.NewMemory(cache.MemoryConfig{}) }
	}

	for name, register := range map[string]fx.Option{
		"ProvideStore":       cache.ProvideStore("memory", own),
		"ProvidePinnedStore": cache.ProvidePinnedStore("memory", own),
	} {
		var err error

		require.NotPanics(t, func() {
			err = appErr(cache.Module, register, cache.ProvideInstance("sessions"),
				provideConfig(cache.Config[noStores]{"sessions": {}}))
		}, name)
		require.ErrorIs(t, err, cache.ErrInvalidBuild, name)
		assert.Contains(t, err.Error(), `"memory"`, name)
	}
}

func TestModuleConfigWithItsInputMissingFailsStartup(t *testing.T) {
	t.Parallel()

	type app struct{ Cache cache.Config[noStores] }

	// The Config is optional to Module, and fx takes an optional input whose constructor can't be called for one that
	// was never given, which would leave every instance on an empty entry and no word of it.
	err := appErr(cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"),
		cache.ProvideConfig(func(a app) cache.Config[noStores] { return a.Cache }))

	require.Error(t, err)
	assert.ErrorContains(t, err, "missing type: cache_test.app")
}

func TestModuleConfigConstructorOfAnotherShape(t *testing.T) {
	t.Parallel()

	for name, constructor := range map[string]any{
		"a map, not a Config":         func() map[string]cache.InstanceConfig[noStores] { return nil },
		"store sections not a struct": func() cache.Config[int] { return nil },
		"a pointer to a Config":       func() *cache.Config[noStores] { return &cache.Config[noStores]{} },
	} {
		err := appErr(cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"),
			cache.ProvideConfig(constructor))

		require.ErrorIs(t, err, cache.ErrInvalidBuild, name)
		assert.Contains(t, err.Error(), reflect.TypeOf(constructor).Out(0).String(), name)
	}
}

func TestModuleNoInstanceDeclared(t *testing.T) {
	t.Parallel()

	for name, opts := range map[string][]fx.Option{
		"with a store listed": {cache.ProvideMemory()},
		"with none":           nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			startApp(t, append(opts, cache.Module)...)
		})
	}
}

func TestModuleASecondInstanceChangesNothingForTheFirst(t *testing.T) {
	t.Parallel()

	for name, opts := range map[string][]fx.Option{
		"alone":           nil,
		"beside a second": {cache.ProvideInstance("limiter")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var c *cache.Cache

			startApp(t, append(opts, cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"),
				populateNamed("sessions", &c))...)

			require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))
		})
	}
}

func TestModuleInstanceNothingAsksForIsNeverOpened(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t)) // Any call fails the test: nothing opens.

	startApp(t, cache.Module, cache.ProvideStore("mock", fixed(store)), cache.ProvideInstance("sessions"),
		fx.Invoke(func(caches *cache.Caches) error { return caches.CheckName("sessions") }))
}

func TestModuleNamedCacheKeepsItsOwnValues(t *testing.T) {
	t.Parallel()

	var c *cache.Cache

	type consumer struct{ limiter *cache.Cache }

	var got consumer

	startApp(t, cache.Module, cache.ProvideMemory(),
		cache.ProvideInstance("sessions"), cache.ProvideInstance("limiter"),
		fx.Provide(func(caches *cache.Caches) (consumer, error) {
			limiter, err := caches.Cache("limiter")

			return consumer{limiter: limiter}, err
		}),
		populateNamed("sessions", &c), fx.Populate(&got),
	)

	require.NoError(t, got.limiter.Put(t.Context(), "k", "v", time.Minute))

	_, found, err := c.Get[string](t.Context(), "k")
	require.NoError(t, err)
	assert.False(t, found, "sessions doesn't read the limiter's values")
}

func TestModuleConsumerCacheOpensBeforeItsHooks(t *testing.T) {
	t.Parallel()

	var hookErr error

	app := fxtest.New(t, cache.Module, cache.ProvideMemory(),
		cache.ProvideInstance("sessions"), cache.ProvideInstance("limiter"),
		fx.Invoke(func(lc fx.Lifecycle, caches *cache.Caches) error {
			limiter, err := caches.Cache("limiter")
			if err != nil {
				return err
			}

			lc.Append(fx.StartHook(func(ctx context.Context) {
				hookErr = limiter.Put(ctx, "k", "v", time.Minute)
			}))

			return nil
		}),
	)

	app.RequireStart()
	app.RequireStop()

	require.NoError(t, hookErr)
}

// populateNamed asks Caches for the cache named name while the app is built, so it opens with the app, and fills c
// with it.
func populateNamed(name string, c **cache.Cache) fx.Option {
	return fx.Invoke(func(caches *cache.Caches) error {
		named, err := caches.Cache(name)
		*c = named

		return err
	})
}

// asking asks Caches for the cache named name while the app is built, so it opens with the app.
func asking(name string) fx.Option {
	return populateNamed(name, new(*cache.Cache))
}

// uncomparableStore is a store held by value whose type == can't compare, since it holds a map, counting its opens and
// closes.
type uncomparableStore struct {
	*cache.Memory

	opts          map[string]string
	opens, closes *atomic.Int32
}

func (s uncomparableStore) Open(ctx context.Context) error {
	s.opens.Add(1)

	return s.Memory.Open(ctx)
}

func (s uncomparableStore) Close(ctx context.Context) error {
	s.closes.Add(1)

	return s.Memory.Close(ctx)
}

func TestModuleInstanceOnAnUncomparableStoreOpensOnce(t *testing.T) {
	t.Parallel()

	var opens, closes atomic.Int32

	store := uncomparableStore{
		Memory: cache.NewMemory(cache.MemoryConfig{}),
		opts:   map[string]string{"kind": "value"},
		opens:  &opens,
		closes: &closes,
	}

	var first, second *cache.Cache

	app := fxtest.New(t, cache.Module, cache.ProvideStore("odd", fixed(store)), cache.ProvideInstance("main"),
		populateNamed("main", &first), populateNamed("main", &second))

	app.RequireStart()
	app.RequireStop()

	assert.Same(t, first, second)
	assert.Equal(t, int32(1), opens.Load(), "the store opens once")
	assert.Equal(t, int32(1), closes.Load(), "the store closes once")
}

// requireHolds fails the test unless store holds "v" under k.
func requireHolds(t *testing.T, store cache.Store) {
	t.Helper()

	value, _, err := store.Get(t.Context(), "k")
	require.NoError(t, err)
	require.Equal(t, `"v"`, string(value))
}

func TestReplaceStoreNeedsNoneOfTheInstancesConfig(t *testing.T) {
	t.Parallel()

	type stores struct {
		Redis redisSection `mapstructure:"redis" validate:"-"`
	}

	// unbuildable registers name as a store whose factory fails the test.
	unbuildable := func(register func(string, any, ...fx.Annotation) fx.Option, name string) fx.Option {
		return register(name, func() func(string, redisSection) (cache.Store, error) {
			return func(string, redisSection) (cache.Store, error) {
				assert.Fail(t, "a replaced instance's own store was built")

				return nil, errStore
			}
		})
	}

	for name, opts := range map[string][]fx.Option{
		"several stores and no choice": {
			cache.ProvideMemory(), unbuildable(cache.ProvideStore, "redis"), cache.ProvideInstance("sessions"),
		},
		"a store the app doesn't list": {
			cache.ProvideMemory(), unbuildable(cache.ProvideStore, "redis"), cache.ProvideInstance("sessions"),
			provideConfig(cache.Config[stores]{"sessions": {Store: "etcd"}}),
		},
		"a store picked": {
			unbuildable(cache.ProvideStore, "redis"), cache.ProvideInstance("sessions"),
			provideConfig(cache.Config[stores]{"sessions": {Store: "redis"}}),
		},
		"a pinned instance": {
			unbuildable(cache.ProvidePinnedStore, "tiered"),
			cache.ProvideInstance("sessions", cache.PinStore("tiered")),
		},
		"no store listed": {cache.ProvideInstance("sessions")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var c *cache.Cache

			double := cache.NewMemory(cache.MemoryConfig{})

			startApp(t, append(opts, cache.Module, cache.ReplaceStore("sessions", double),
				populateNamed("sessions", &c))...)

			require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))
			requireHolds(t, double)
		})
	}
}

func TestReplaceStoreStillNeedsTheStoresTheAppsSectionsName(t *testing.T) {
	t.Parallel()

	type stores struct {
		Redis redisSection `mapstructure:"redis" validate:"-"`
	}

	opts := []fx.Option{
		cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"),
		cache.ReplaceStore("sessions", cache.NewMemory(cache.MemoryConfig{})),
		provideConfig(cache.Config[stores]{"sessions": {Store: "redis"}}),
	}

	err := appErr(opts...)

	require.ErrorIs(t, err, cache.ErrUndeclared)
	require.ErrorContains(t, err, "redis")

	require.NoError(t, appErr(append(opts, cache.ProvideStore("redis", func() func(string, redisSection) cache.Store {
		return func(string, redisSection) cache.Store { return cache.NewMemory(cache.MemoryConfig{}) }
	}))...), "listing the store is enough")
}

func TestReplaceStoreLeavesTheOtherInstancesReal(t *testing.T) {
	t.Parallel()

	var (
		sessions, limiter *cache.Cache
		caches            *cache.Caches
	)

	double := cache.NewMemory(cache.MemoryConfig{})

	startApp(t, cache.Module, cache.ProvideMemory(),
		cache.ProvideInstance("sessions"), cache.ProvideInstance("limiter"),
		cache.ReplaceStore("sessions", double), fx.Populate(&caches),
		populateNamed("sessions", &sessions), populateNamed("limiter", &limiter))

	require.NoError(t, limiter.Put(t.Context(), "k", "v", time.Minute))

	value, _, err := double.Get(t.Context(), "k")
	require.NoError(t, err)
	assert.Nil(t, value, "limiter's value isn't in the double")
	assert.True(t, cache.OnMemory(cache.StoreOf(caches, "limiter")))

	require.NoError(t, sessions.Put(t.Context(), "k", "v", time.Minute))
	requireHolds(t, double)
}

func TestReplaceStoreBeneathALayer(t *testing.T) {
	t.Parallel()

	layer := NewMockLayered(gomock.NewController(t))
	double := cache.NewMemory(cache.MemoryConfig{})

	layer.EXPECT().Under().Return("beneath").AnyTimes()
	layer.EXPECT().OpenOver(gomock.Any(), double).Return(nil)
	layer.EXPECT().Close(gomock.Any()).Return(nil)

	startApp(t, cache.Module, layeredOver(layer), cache.ProvideMemory(), cache.ProvideInstance("beneath"),
		cache.ReplaceStore("beneath", double), asking("layer"))
}

func TestReplaceStoreOfALayerOpensThePlainDoubleAlone(t *testing.T) {
	t.Parallel()

	var c *cache.Cache

	ctrl := gomock.NewController(t) // Any call to the layer or what's beneath it fails the test.
	double := cache.NewMemory(cache.MemoryConfig{})

	startApp(t, cache.Module, layeredOver(NewMockLayered(ctrl)),
		cache.ProvideStore("plain", fixed(NewMockStore(ctrl))), cache.ProvideInstance("beneath"),
		cache.ReplaceStore("layer", double), populateNamed("layer", &c))

	require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))
	requireHolds(t, double)
}

func TestReplaceStoreOfAnInstanceNobodyDeclares(t *testing.T) {
	t.Parallel()

	err := appErr(cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"),
		cache.ProvideInstance("limiter"), cache.ReplaceStore("sesions", cache.NewMemory(cache.MemoryConfig{})))

	require.ErrorIs(t, err, cache.ErrUndeclared)
	require.ErrorContains(t, err, `"sesions"`)
	assert.ErrorContains(t, err, "declared: limiter, sessions")
}

func TestReplaceStoreTwice(t *testing.T) {
	t.Parallel()

	err := appErr(cache.Module, cache.ProvideMemory(), cache.ProvideInstance("sessions"),
		cache.ReplaceStore("sessions", cache.NewMemory(cache.MemoryConfig{})),
		cache.ReplaceStore("sessions", cache.NewMemory(cache.MemoryConfig{})))

	require.ErrorIs(t, err, cache.ErrDuplicateInstance)
	assert.ErrorContains(t, err, `"sessions"`)
}

func TestReplaceStoreWithAnInvalidName(t *testing.T) {
	t.Parallel()

	err := appErr(cache.Module, cache.ReplaceStore("Sessions", cache.NewMemory(cache.MemoryConfig{})))

	require.ErrorIs(t, err, cache.ErrInvalidName)
}
