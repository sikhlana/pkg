package check_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/tools/release/internal/check"
)

func TestGoreleaseRunnerCarriesTheMemoryCap(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "gorelease")
	require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o700))

	runner, err := check.GoreleaseRunner(bin, 512)(t.Context())
	require.NoError(t, err)

	assert.Equal(t, bin, runner.Path)
	assert.Equal(t, uint64(512)<<20, runner.MemoryLimit)
}

func TestGoreleaseRunnerFindsTheBinaryOnPath(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "gorelease"), []byte("#!/bin/sh\n"), 0o700))
	t.Setenv("PATH", dir)

	runner, err := check.GoreleaseRunner("gorelease", 512)(t.Context())
	require.NoError(t, err)

	assert.Equal(t, filepath.Join(dir, "gorelease"), runner.Path)
}

func TestGoreleaseRunnerWithoutTheBinary(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	_, err := check.GoreleaseRunner("gorelease", 512)(t.Context())
	require.ErrorContains(t, err, "finding gorelease")
}
