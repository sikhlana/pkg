package gorelease_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/tools/release/gorelease"
)

// standInMiB, when set, makes the test binary stand in for gorelease: it allocates that many MiB, printing as it goes,
// then prints a suggestion and exits, or holds its memory when standInHold is set too.
const (
	standInMiB  = "GORELEASE_STAND_IN_MIB"
	standInHold = "GORELEASE_STAND_IN_HOLD"
)

func TestMain(m *testing.M) {
	// Checked before m.Run, whose flag parsing would reject gorelease's -base=... argument.
	if mib := os.Getenv(standInMiB); mib != "" {
		standIn(mib, os.Getenv(standInHold) != "")
	}

	os.Exit(m.Run())
}

// standIn allocates mib MiB a few MiB at a time, touching every page so it's resident.
func standIn(mib string, hold bool) {
	target, err := strconv.Atoi(mib)
	if err != nil {
		panic(err)
	}

	const chunk = 4

	var held [][]byte

	for allocated := 0; allocated < target; allocated += chunk {
		block := make([]byte, chunk<<20)

		for i := range block {
			block[i] = 1
		}

		held = append(held, block)

		fmt.Printf("allocated %d MiB\n", allocated+chunk)
		time.Sleep(10 * time.Millisecond)
	}

	if hold {
		time.Sleep(time.Minute)
	}

	fmt.Println("Suggested version: v0.2.0 (with tag logger/v0.2.0)")
	runtime.KeepAlive(held)
	os.Exit(0)
}

// standInRunner returns a Runner for the test binary standing in for gorelease, allocating mib MiB.
func standInRunner(t *testing.T, mib int, hold bool) gorelease.Runner {
	t.Helper()

	t.Setenv(standInMiB, strconv.Itoa(mib))

	if hold {
		t.Setenv(standInHold, "1")
	}

	bin, err := os.Executable()
	require.NoError(t, err)

	return gorelease.Runner{Path: bin, Timeout: 30 * time.Second}
}

// fake writes a shell script standing in for gorelease and returns a Runner for it.
func fake(t *testing.T, script string) gorelease.Runner {
	t.Helper()

	bin := filepath.Join(t.TempDir(), "gorelease")
	require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\n"+script), 0o700))

	return gorelease.Runner{Path: bin}
}

func TestRunParsesTheSuggestion(t *testing.T) {
	runner := fake(t, "echo '# summary'\necho 'Suggested version: v0.2.0 (with tag logger/v0.2.0)'\n")

	result, err := runner.Run(t.Context(), t.TempDir(), "v0.1.0")
	require.NoError(t, err)

	assert.Equal(t, "v0.2.0", result.Suggested)
	assert.False(t, result.Failed)
	assert.False(t, result.Incompatible)
}

func TestRunPassesTheBaseWithTheWorkspaceOff(t *testing.T) {
	runner := fake(t, `echo "$1 GOWORK=$GOWORK"`+"\n")

	result, err := runner.Run(t.Context(), t.TempDir(), gorelease.BaseNone)
	require.NoError(t, err)

	assert.Equal(t, "-base=none GOWORK=off", result.Output)
}

func TestRunReportsAFailedComparison(t *testing.T) {
	runner := fake(t, "echo 'Incompatible changes were detected.'\nexit 1\n")

	result, err := runner.Run(t.Context(), t.TempDir(), "v1.2.0")
	require.NoError(t, err)

	assert.True(t, result.Failed)
	assert.True(t, result.Incompatible)
	assert.Empty(t, result.Suggested)
}

func TestRunTimesOut(t *testing.T) {
	runner := fake(t, "echo 'fetching'\nexec sleep 30\n")
	runner.Timeout = 3 * time.Second

	start := time.Now()

	result, err := runner.Run(t.Context(), t.TempDir(), "v0.1.0")

	require.ErrorIs(t, err, gorelease.ErrTimeout)
	assert.Contains(t, err.Error(), "gorelease timed out after 3s against v0.1.0")
	assert.Contains(t, err.Error(), "a stalled download of the base version")
	assert.Contains(t, err.Error(), "x/exp/apidiff recursing slowly on a cycle of generic methods")
	assert.NotContains(t, err.Error(), "fetching", "the output is the Result's, not the error's")
	assert.Equal(t, "fetching", result.Output, "the output so far shows where it stalled")
	assert.Less(t, time.Since(start), 15*time.Second)
}

func TestRunWithoutTheBinary(t *testing.T) {
	runner := gorelease.Runner{Path: filepath.Join(t.TempDir(), "missing")}

	_, err := runner.Run(t.Context(), t.TempDir(), "v0.1.0")
	require.ErrorContains(t, err, "running gorelease")
}

func TestRunStopsPastTheMemoryLimit(t *testing.T) {
	runner := standInRunner(t, 1024, true)
	runner.MemoryLimit = 64 << 20

	start := time.Now()

	result, err := runner.Run(t.Context(), t.TempDir(), "v0.1.0")

	require.ErrorIs(t, err, gorelease.ErrMemoryLimit)
	assert.Less(t, time.Since(start), 5*time.Second)
	assert.Contains(t, err.Error(), "gorelease exceeded its memory limit of 64 MiB")
	assert.Contains(t, err.Error(), "against v0.1.0")
	assert.Contains(t, err.Error(), "cycle of generic methods")
	assert.Contains(t, err.Error(), "avoid that shape until apidiff is fixed")
	assert.NotContains(t, err.Error(), "allocated", "the output is the Result's, not the error's")
	assert.Contains(t, result.Output, "allocated 4 MiB", "the output so far shows how far it got")
}

func TestRunUnderTheMemoryLimit(t *testing.T) {
	runner := standInRunner(t, 32, false)
	runner.MemoryLimit = 512 << 20

	result, err := runner.Run(t.Context(), t.TempDir(), "v0.1.0")
	require.NoError(t, err)

	assert.Equal(t, "v0.2.0", result.Suggested)
	assert.False(t, result.Failed)
}

func TestRunReportsACancelledParent(t *testing.T) {
	runner := standInRunner(t, 32, true)
	runner.MemoryLimit = 512 << 20

	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(time.Second, cancel)

	_, err := runner.Run(ctx, t.TempDir(), "v0.1.0")

	require.ErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, gorelease.ErrMemoryLimit)
	require.NotErrorIs(t, err, gorelease.ErrTimeout)
}
