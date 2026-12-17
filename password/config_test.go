package password_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/password"
)

func TestDefaults(t *testing.T) {
	t.Parallel()

	cfg := password.Config{}
	require.NoError(t, configvalidator.Validate(&cfg))

	s := hash(t, newHasher(t, cfg, password.Settings{}), "correct horse")

	assert.Regexp(t, `^\$argon2id\$v=19\$m=65536,t=3,p=4\$`, s)
}

func TestConfigBounds(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		cfg password.Config
		key string
	}{
		"too little memory":        {password.Config{Memory: 1 << 20}, "memory"},
		"negative memory":          {password.Config{Memory: -1}, "memory"},
		"memory above 1 GiB":       {password.Config{Memory: 1<<30 + 1}, "memory"},
		"negative concurrency cap": {password.Config{MaxConcurrent: -1}, "max_concurrent"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := configvalidator.Validate(&tc.cfg)
			require.Error(t, err)

			verr, ok := errors.AsType[*configvalidator.Error](err)
			require.True(t, ok)
			assert.Equal(t, tc.key, verr.Key)
		})
	}
}

func TestSettingsBounds(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		settings password.Settings
		key      string
	}{
		"iterations above 16":  {password.Settings{Iterations: 17}, "Settings.Iterations"},
		"negative iterations":  {password.Settings{Iterations: -1}, "Settings.Iterations"},
		"too many lanes":       {password.Settings{Parallelism: 300}, "Settings.Parallelism"},
		"negative parallelism": {password.Settings{Parallelism: -1}, "Settings.Parallelism"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h, err := password.New(small, tc.settings)
			require.Error(t, err)
			assert.Nil(t, h)

			verr, ok := errors.AsType[*configvalidator.Error](err)
			require.True(t, ok)
			assert.Equal(t, tc.key, verr.Key)
		})
	}
}

func TestSettingsGiven(t *testing.T) {
	t.Parallel()

	s := hash(t, newHasher(t, password.Config{Memory: 128 << 10}, password.Settings{Iterations: 2, Parallelism: 1}),
		"correct horse")

	assert.Regexp(t, `^\$argon2id\$v=19\$m=128,t=2,p=1\$`, s)
}

func TestCostParametersAreNotOperatorConfig(t *testing.T) {
	t.Parallel()

	keys := configKeys(reflect.TypeFor[password.Config](), "")

	assert.ElementsMatch(t, []string{"memory", "max_concurrent"}, keys)
	assert.NotContains(t, keys, "iterations")
	assert.NotContains(t, keys, "parallelism")
}

func TestConfigMemoryIsASize(t *testing.T) {
	t.Parallel()

	t.Run("8MiB", func(t *testing.T) {
		t.Parallel()

		var cfg password.Config
		require.NoError(t, cfg.Memory.UnmarshalText([]byte("8MiB")))
		require.NoError(t, configvalidator.Validate(&cfg))

		assert.Regexp(t, `^\$argon2id\$v=19\$m=8192,t=1,p=1\$`, hash(t, newHasher(t, cfg, fast), "correct horse"))
	})

	t.Run("8MB", func(t *testing.T) {
		t.Parallel()

		var cfg password.Config
		require.NoError(t, cfg.Memory.UnmarshalText([]byte("8MB")))

		verr, ok := errors.AsType[*configvalidator.Error](configvalidator.Validate(&cfg))
		require.True(t, ok)
		assert.Equal(t, "memory", verr.Key)
	})
}

func TestBoundsEdgesValid(t *testing.T) {
	t.Parallel()

	for name, cfg := range map[string]password.Config{
		"memory at 8 MiB":   {Memory: 8 << 20},
		"memory at 1 GiB":   {Memory: 1 << 30},
		"a concurrency cap": {MaxConcurrent: 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			require.NoError(t, configvalidator.Validate(&cfg))
		})
	}

	for name, s := range map[string]password.Settings{
		"16 iterations": {Iterations: 16},
		"255 lanes":     {Parallelism: 255},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := password.New(small, s)
			require.NoError(t, err)
		})
	}
}
