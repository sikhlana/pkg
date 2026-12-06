package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGoreleaseRunnerCarriesTheMemoryCap(t *testing.T) {
	runner, err := goreleaseRunner("/opt/gorelease", t.TempDir(), t.TempDir(), 512)(t.Context())
	require.NoError(t, err)

	assert.Equal(t, "/opt/gorelease", runner.Path)
	assert.Equal(t, uint64(512)<<20, runner.MemoryLimit)
}
