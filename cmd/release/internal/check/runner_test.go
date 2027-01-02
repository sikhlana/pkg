package check_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"

	"go.saifmahmud.name/pkg/cmd/release/internal/check"
	"go.saifmahmud.name/pkg/cmd/release/internal/fixture"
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

// TestRunnerFailsWhenInterrupted cancels the caller's context while the licence pass's go list runs, as a signal
// would, and expects the app to fail rather than stop cleanly.
func TestRunnerFailsWhenInterrupted(t *testing.T) {
	f := fixture.New(t)
	f.Write("tools/gen/go.mod", goMod(fixture.ModulePrefix+"/tools/gen"))
	t.Chdir(f.Root)

	// A stand-in for go that marks the listing as started and then hangs until it's killed.
	started := filepath.Join(t.TempDir(), "started")
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "go"),
		[]byte("#!/bin/sh\ntouch '"+started+"'\nexec sleep 60\n"), 0o700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go cancelOnceExists(ctx, started, cancel)

	err := kernelrun.Run(ctx, kernelrun.Options{},
		fx.Supply(slog.New(slog.DiscardHandler)),
		check.WithRequest(check.Request{
			Base:               "HEAD",
			Gorelease:          "gorelease",
			GoreleaseMemoryMiB: 1,
			Jobs:               1,
			Out:                io.Discard,
			Getenv:             func(string) string { return "" },
		}),
		check.ProvideRunner(),
	)
	require.ErrorIs(t, err, kernelrun.ErrInterrupted)
	require.ErrorIs(t, err, context.Canceled)
}

// cancelOnceExists calls cancel once a file exists at path, polling until ctx ends.
func cancelOnceExists(ctx context.Context, path string, cancel context.CancelFunc) {
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()

	for {
		if _, err := os.Stat(path); err == nil {
			cancel()

			return
		}

		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
