package lock_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/lock"
)

// noStores is the store sections of an app whose stores take none.
type noStores struct{}

// redisSection is the section of the store the tests register as redis.
type redisSection struct {
	KeyPrefix string `mapstructure:"key_prefix" validate:"required"`
}

// appStores is the store sections of an app that lists redis.
type appStores struct {
	Redis redisSection `mapstructure:"redis" validate:"-"`
}

// provideConfig gives lock cfg, as an app's own constructor does.
func provideConfig[S any](cfg lock.Config[S]) fx.Option {
	return lock.ProvideConfig(func() lock.Config[S] { return cfg })
}

func TestConfigsDifferByStoreAlone(t *testing.T) {
	t.Parallel()

	section := appStores{Redis: redisSection{KeyPrefix: "billing"}}

	for store, inRedis := range map[string]bool{"memory": false, "redis": true} {
		t.Run(store, func(t *testing.T) {
			t.Parallel()

			var (
				redis  lock.Memory
				locker *lock.Locker
			)

			startApp(t, lock.ProvideMemory(), provideRedis(&redis),
				provideConfig(lock.Config[appStores]{Store: store, Stores: section}), fx.Populate(&locker))

			ok, err := locker.Lock("nightly", time.Minute).TryAcquire(t.Context())
			require.NoError(t, err)
			require.True(t, ok)

			free, err := redis.Acquire(t.Context(), "nightly", "another", time.Minute)
			require.NoError(t, err)
			assert.Equal(t, inRedis, !free, "redis holds the lock only when it's picked")
		})
	}
}

func TestPickedStoresSectionIsCheckedOnceSomethingTakesALock(t *testing.T) {
	t.Parallel()

	opts := []fx.Option{
		lock.ProvideMemory(), provideRedis(&lock.Memory{}),
		provideConfig(lock.Config[appStores]{Store: "redis"}),
	}

	startApp(t, opts...)

	err := appErr(append(opts, fx.Invoke(func(*lock.Locker) {}))...)

	assert.ErrorContains(t, err, "lock.redis.key_prefix: fails required")
}

func TestSectionForAStoreTheAppDoesNotListFailsStartup(t *testing.T) {
	t.Parallel()

	err := appErr(lock.ProvideMemory(), provideConfig(lock.Config[appStores]{Store: "memory"}))

	require.ErrorIs(t, err, lock.ErrUndeclared)
	require.ErrorContains(t, err, "field Redis")
	assert.ErrorContains(t, err, "registered: memory")
}

func TestSectionOfAnotherTypeFailsStartup(t *testing.T) {
	t.Parallel()

	type stores struct {
		Redis noStores `mapstructure:"redis" validate:"-"`
	}

	err := appErr(provideRedis(&lock.Memory{}), provideConfig(lock.Config[stores]{}))

	require.ErrorIs(t, err, lock.ErrInvalidBuild)
	require.ErrorContains(t, err, "lock_test.noStores")
	assert.ErrorContains(t, err, "lock_test.redisSection")
}

func TestStoreTheConfigNamesNoSectionForGetsAZeroOne(t *testing.T) {
	t.Parallel()

	got := redisSection{KeyPrefix: "unset"}

	startApp(t,
		lock.ProvideStore("redis", func() func(redisSection) lock.Store {
			return func(c redisSection) lock.Store {
				got = c

				return &lock.Memory{}
			}
		}),
		provideConfig(lock.Config[noStores]{Store: "redis"}),
		fx.Invoke(func(*lock.Locker) {}),
	)

	assert.Zero(t, got)
}

func TestConfigEmbeddedInTheAppsOwnFailsStartup(t *testing.T) {
	t.Parallel()

	// The section's shape before the app's sections were lock's type parameter: its own field would go unread.
	type section struct {
		lock.Config[noStores] `mapstructure:",squash"`

		Redis redisSection `mapstructure:"redis" validate:"-"`
	}

	err := appErr(lock.ProvideMemory(), lock.ProvideConfig(func() section { return section{} }))

	require.ErrorIs(t, err, lock.ErrInvalidBuild)
	assert.ErrorContains(t, err, "lock_test.section")
}

func TestConfigWhoseSectionsAreNotAStructFailsStartup(t *testing.T) {
	t.Parallel()

	err := appErr(lock.ProvideMemory(), lock.ProvideConfig(func() lock.Config[int] { return lock.Config[int]{} }))

	require.ErrorIs(t, err, lock.ErrInvalidBuild)
	assert.ErrorContains(t, err, "lock.Config[int]")
}

func TestConfigWhoseInputIsMissingFailsStartup(t *testing.T) {
	t.Parallel()

	type appConfig struct{ Lock lock.Config[noStores] }

	err := appErr(lock.ProvideMemory(),
		lock.ProvideConfig(func(c appConfig) lock.Config[noStores] { return c.Lock }))

	assert.ErrorContains(t, err, "missing type: lock_test.appConfig")
}
