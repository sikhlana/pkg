package cache_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/config/configvalidator"
)

func TestConfigDefaultRequired(t *testing.T) {
	t.Parallel()

	err := configvalidator.Validate(&cache.Config{})

	require.Error(t, err)

	verr, ok := errors.AsType[*configvalidator.Error](err)
	require.True(t, ok)
	assert.Equal(t, "default", verr.Key)
}

func TestConfigMemorySectionsUnchecked(t *testing.T) {
	t.Parallel()

	require.NoError(t, configvalidator.Validate(&cache.Config{
		Default: "memory",
		Memory:  map[string]cache.MemoryConfig{"limiter": {MaxBytes: -1}},
	}))
}
