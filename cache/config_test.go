package cache_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/config/configloader"
	"go.saifmahmud.name/pkg/config/configsize"
)

// redisSection and tieredSection stand in for store modules' sections in the app's store-sections struct.
type (
	redisSection struct {
		KeyPrefix string `mapstructure:"key_prefix" validate:"required"`
	}

	tieredSection struct {
		MaxSize configsize.Bytes `mapstructure:"max_size"`
	}
)

// appStores is an app's store-sections struct, as an app names the stores it lists besides memory.
type appStores struct {
	Redis  redisSection  `mapstructure:"redis"  validate:"-"`
	Tiered tieredSection `mapstructure:"tiered" validate:"-"`
}

// appConfig is an application config holding cache's section, as configloader loads it.
type appConfig struct {
	Cache cache.Config[appStores] `mapstructure:"cache"`
}

// loadConfig loads an appConfig from a YAML file holding contents.
func loadConfig(t *testing.T, contents string) (appConfig, error) {
	t.Helper()

	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(contents), 0o600))

	return configloader.Load(configloader.Options[appConfig]{
		Name:     "cachetest",
		Filename: file,
		Logger:   slog.New(slog.DiscardHandler),
	})
}

func TestConfigLoadsByInstanceThroughConfigloader(t *testing.T) {
	t.Parallel()

	cfg, err := loadConfig(t, `
cache:
  sessions:
    store: redis
    redis:
      key_prefix: app
  limiter:
    store: memory
    memory:
      max_size: 64MiB
  hot:
    tiered:
      max_size: 16MiB
`)
	require.NoError(t, err)

	assert.Equal(t, cache.Config[appStores]{
		"sessions": {Store: "redis", Stores: appStores{Redis: redisSection{KeyPrefix: "app"}}},
		"limiter":  {Store: "memory", Memory: cache.MemoryConfig{MaxSize: 64 * configsize.MiB}},
		"hot":      {Stores: appStores{Tiered: tieredSection{MaxSize: 16 * configsize.MiB}}},
	}, cfg.Cache)
}

func TestConfigUnchosenSectionIsNotChecked(t *testing.T) {
	t.Parallel()

	cfg, err := loadConfig(t, "cache:\n  sessions:\n    store: memory\n    redis:\n      key_prefix: \"\"\n")
	require.NoError(t, err)

	assert.Equal(t, "memory", cfg.Cache["sessions"].Store)
}

func TestConfigSectionForAStoreTheConfigDoesNotNameFailsAtLoad(t *testing.T) {
	t.Parallel()

	type onlyRedis struct {
		Redis redisSection `mapstructure:"redis" validate:"-"`
	}

	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte("cache:\n  hot:\n    tiered:\n      max_size: 16MiB\n"), 0o600))

	_, err := configloader.Load(configloader.Options[struct {
		Cache cache.Config[onlyRedis] `mapstructure:"cache"`
	}]{Name: "cachetest", Filename: file, Logger: slog.New(slog.DiscardHandler)})

	require.ErrorIs(t, err, configloader.ErrUnknownKeys)
	assert.Contains(t, err.Error(), "cache.hot.tiered")
}

func TestConfigLeftoverDefaultFailsAtLoad(t *testing.T) {
	t.Parallel()

	_, err := loadConfig(t, "cache:\n  default: sessions\n  sessions:\n    store: memory\n")

	require.ErrorIs(t, err, configloader.ErrUndecodableValue)
	assert.Contains(t, err.Error(), "cache[default]")
}
