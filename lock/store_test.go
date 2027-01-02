package lock_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/lock"
)

// Interface check for the store the package exports.
var _ lock.Store = (*lock.Memory)(nil)

// provideRedis registers store as redis, once its section is found to be right.
func provideRedis(store lock.Store) fx.Option {
	return lock.ProvideStore("redis", func() func(redisSection) (lock.Store, error) {
		return func(c redisSection) (lock.Store, error) {
			if err := configvalidator.Validate(&c); err != nil {
				return nil, err
			}

			return store, nil
		}
	})
}

// provideMock registers store under name, as one that takes no section.
func provideMock(name string, store lock.Store) fx.Option {
	return lock.ProvideStore(name, func() func(struct{}) lock.Store {
		return func(struct{}) lock.Store { return store }
	})
}

func TestStoreNotRegisteredFailsStartup(t *testing.T) {
	t.Parallel()

	err := appErr(lock.ProvideMemory(), provideConfig(lock.Config[noStores]{Store: "etcd"}))

	require.ErrorIs(t, err, lock.ErrUndeclared)
	assert.ErrorContains(t, err, `lock.store "etcd" names no declared store; declared: memory`)
}

func TestStoreOnlyRegisteredNeedsNoChoice(t *testing.T) {
	t.Parallel()

	for name, opts := range map[string][]fx.Option{
		"no config":   nil,
		"store unset": {provideConfig(lock.Config[noStores]{})},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var locker *lock.Locker

			startApp(t, append(opts, lock.ProvideMemory(), fx.Populate(&locker))...)
			requireExclusive(t, locker)
		})
	}
}

func TestStoreSeveralAndNoChoice(t *testing.T) {
	t.Parallel()

	err := appErr(lock.ProvideMemory(), provideRedis(&lock.Memory{}), provideConfig(lock.Config[appStores]{}))

	require.ErrorIs(t, err, lock.ErrChoiceRequired)
	require.ErrorContains(t, err, "lock.store is unset")
	assert.ErrorContains(t, err, "declared: memory, redis")
}

func TestStoreNoneRegistered(t *testing.T) {
	t.Parallel()

	for name, opts := range map[string][]fx.Option{
		"store memory": {provideConfig(lock.Config[noStores]{Store: "memory"})},
		"no config":    nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := appErr(opts...)

			require.ErrorIs(t, err, lock.ErrNothingDeclared)
			assert.ErrorContains(t, err, "lock")
		})
	}
}

func TestStoreDuplicateName(t *testing.T) {
	t.Parallel()

	err := appErr(lock.ProvideMemory(), provideMock("memory", NewMockStore(gomock.NewController(t))))

	require.ErrorIs(t, err, lock.ErrDuplicateStore)
	assert.ErrorContains(t, err, `"memory"`)
}

func TestStoreInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "a:b", "a b", "ä", "Redis", "redis.eu"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := appErr(lock.ProvideMemory(), provideMock(name, NewMockStore(gomock.NewController(t))))

			require.ErrorIs(t, err, lock.ErrInvalidName)
		})
	}
}

func TestStoreConstructorOfAnotherShapeFailsStartup(t *testing.T) {
	t.Parallel()

	for name, constructor := range map[string]any{
		"a store, no factory":      func() lock.Store { return &lock.Memory{} },
		"a factory taking a name":  func() func(string, redisSection) lock.Store { return nil },
		"a factory of another":     func() func(redisSection) *lock.Locker { return nil },
		"a factory of no section":  func() func() lock.Store { return nil },
		"not a func":               &lock.Memory{},
		"a factory given directly": func(redisSection) lock.Store { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := appErr(lock.ProvideStore("redis", constructor))

			require.ErrorIs(t, err, lock.ErrInvalidBuild)
			assert.ErrorContains(t, err, `store "redis"`)
		})
	}
}

func TestStoreNotPickedIsNeverBuilt(t *testing.T) {
	t.Parallel()

	startApp(t,
		lock.ProvideMemory(),
		lock.ProvideStore("redis", func() func(redisSection) (lock.Store, error) {
			return func(redisSection) (lock.Store, error) {
				assert.Fail(t, "a store that isn't picked was built")

				return nil, errStore
			}
		}),
		provideConfig(lock.Config[appStores]{Store: "memory"}),
		fx.Invoke(func(*lock.Locker) {}),
	)
}

func TestStorePickedOpensAndCloses(t *testing.T) {
	t.Parallel()

	startApp(t, lock.ProvideMemory(), provideMock("mock", mockStore(t)),
		provideConfig(lock.Config[noStores]{Store: "mock"}), fx.Invoke(func(*lock.Locker) {}))
}

func TestStoreNothingUsesIsNeverBuilt(t *testing.T) {
	t.Parallel()

	startApp(t, lock.ProvideStore("redis", func() func(struct{}) lock.Store {
		return func(struct{}) lock.Store {
			assert.Fail(t, "a store nothing uses was built")

			return &lock.Memory{}
		}
	}))
}

func TestStoreBuildErrorFailsStartupUnderItsKey(t *testing.T) {
	t.Parallel()

	err := appErr(
		lock.ProvideStore("redis", func() func(struct{}) (lock.Store, error) {
			return func(struct{}) (lock.Store, error) { return nil, errStore }
		}),
		fx.Invoke(func(*lock.Locker) {}),
	)

	require.ErrorIs(t, err, errStore)
	assert.ErrorContains(t, err, "lock.redis: store unreachable")
}

func TestReplaceStoreNeedsNoneOfTheAppsConfig(t *testing.T) {
	t.Parallel()

	for name, opts := range map[string][]fx.Option{
		"several stores and no config": {lock.ProvideMemory(), provideRedis(&lock.Memory{})},
		"an incomplete section in use": {
			lock.ProvideMemory(), provideRedis(&lock.Memory{}),
			provideConfig(lock.Config[appStores]{Store: "redis"}),
		},
		"no store listed":    nil,
		"an unlisted choice": {lock.ProvideMemory(), provideConfig(lock.Config[appStores]{Store: "redis"})},
		"a section whose store isn't listed": {
			lock.ProvideMemory(), provideConfig(lock.Config[appStores]{Store: "memory"}),
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var (
				double lock.Memory
				locker *lock.Locker
			)

			startApp(t, append(opts, lock.ReplaceStore(&double), fx.Populate(&locker))...)
			requireExclusive(t, locker)

			free, err := double.Acquire(t.Context(), "nightly", "another", time.Minute)
			require.NoError(t, err)
			assert.False(t, free, "the double holds the lock")
		})
	}
}

func TestReplaceStoreTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	err := appErr(lock.ProvideMemory(), lock.ReplaceStore(&lock.Memory{}), lock.ReplaceStore(&lock.Memory{}))

	assert.ErrorContains(t, err, `lock.Store[name="lock:store::replaced"]`)
}

func TestReplaceStoreOpensAndCloses(t *testing.T) {
	t.Parallel()

	startApp(t, lock.ReplaceStore(mockStore(t)), fx.Invoke(func(*lock.Locker) {}))
}

func TestStoreConstructorsErrorFailsStartup(t *testing.T) {
	t.Parallel()

	errNoClient := errors.New("no client")

	err := appErr(
		lock.ProvideStore("redis", func() (func(struct{}) lock.Store, error) { return nil, errNoClient }),
	)

	require.ErrorIs(t, err, errNoClient)
}
