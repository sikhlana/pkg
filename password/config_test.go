package password_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/password"
)

func TestConfigDefaults(t *testing.T) {
	t.Parallel()

	cfg := password.Config{}
	require.NoError(t, configvalidator.Validate(&cfg))

	s := hash(t, newHasher(cfg), "correct horse")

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
		"iterations above 16":      {password.Config{Iterations: 17}, "iterations"},
		"negative iterations":      {password.Config{Iterations: -1}, "iterations"},
		"too many lanes":           {password.Config{Parallelism: 300}, "parallelism"},
		"negative parallelism":     {password.Config{Parallelism: -1}, "parallelism"},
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

func TestConfigMemoryIsASize(t *testing.T) {
	t.Parallel()

	t.Run("8MiB", func(t *testing.T) {
		t.Parallel()

		cfg := password.Config{Iterations: 1, Parallelism: 1}
		require.NoError(t, cfg.Memory.UnmarshalText([]byte("8MiB")))
		require.NoError(t, configvalidator.Validate(&cfg))

		assert.Regexp(t, `^\$argon2id\$v=19\$m=8192,t=1,p=1\$`, hash(t, newHasher(cfg), "correct horse"))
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

func TestConfigEdgesValid(t *testing.T) {
	t.Parallel()

	for name, cfg := range map[string]password.Config{
		"memory at 8 MiB":   {Memory: 8 << 20},
		"memory at 1 GiB":   {Memory: 1 << 30},
		"16 iterations":     {Iterations: 16},
		"255 lanes":         {Parallelism: 255},
		"a concurrency cap": {MaxConcurrent: 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			require.NoError(t, configvalidator.Validate(&cfg))
		})
	}
}
