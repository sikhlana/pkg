package cache_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/config/configvalidator"
)

func TestConfigNegativeMaxBytesFailsInMemoryMode(t *testing.T) {
	t.Parallel()

	err := configvalidator.Validate(&cache.Config{Mode: "memory", Memory: cache.MemoryConfig{MaxBytes: -1}})

	require.Error(t, err)

	verr, ok := errors.AsType[*configvalidator.Error](err)
	require.True(t, ok)
	assert.Equal(t, "memory.max_bytes", verr.Key)
}

func TestConfigMemorySectionIgnoredInOtherModes(t *testing.T) {
	t.Parallel()

	require.NoError(t, configvalidator.Validate(&cache.Config{Mode: "redis", Memory: cache.MemoryConfig{MaxBytes: -1}}))
}

func TestConfigValidMemorySection(t *testing.T) {
	t.Parallel()

	for _, n := range []int64{0, 1024} {
		require.NoError(
			t,
			configvalidator.Validate(&cache.Config{Mode: "memory", Memory: cache.MemoryConfig{MaxBytes: n}}),
		)
	}
}
