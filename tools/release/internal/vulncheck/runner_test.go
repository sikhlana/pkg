package vulncheck_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/kernelrun"

	"go.saifmahmud.name/pkg/tools/release/internal/fixture"
	"go.saifmahmud.name/pkg/tools/release/internal/githubclient"
	"go.saifmahmud.name/pkg/tools/release/internal/vulncheck"
)

// TestRunnerFailsWhenInterrupted cancels the caller's context while govulncheck scans, as a signal would, and expects
// the app to fail rather than stop cleanly, whether or not the run keeps the issue.
func TestRunnerFailsWhenInterrupted(t *testing.T) {
	for name, runner := range map[string]func(t *testing.T) fx.Option{
		"tracked": func(t *testing.T) fx.Option {
			return fx.Options(
				fx.Provide(func() vulncheck.Tracker { return NewMockTracker(gomock.NewController(t)) }),
				fx.Supply(githubclient.Config{}),
				vulncheck.ProvideRunner(),
			)
		},
		"dry run": func(*testing.T) fx.Option {
			return vulncheck.ProvideDryRunRunner()
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := fixture.New(t)
			f.AddModule("logger", "0.1.0")
			f.Commit("Add logger")
			t.Chdir(f.Root)

			// A stand-in for govulncheck that marks the scan as started and then hangs until it's killed.
			started := filepath.Join(t.TempDir(), "started")
			govulncheck := filepath.Join(t.TempDir(), "govulncheck")
			require.NoError(t, os.WriteFile(govulncheck,
				[]byte("#!/bin/sh\ntouch '"+started+"'\nexec sleep 60\n"), 0o700))

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			go cancelOnceExists(ctx, started, cancel)

			err := kernelrun.Run(ctx, kernelrun.Options{},
				fx.Supply(slog.New(slog.DiscardHandler)),
				vulncheck.WithRequest(vulncheck.Request{
					Govulncheck: govulncheck,
					Jobs:        1,
					Out:         io.Discard,
					Getenv:      func(string) string { return "" },
				}),
				runner(t),
			)
			require.ErrorIs(t, err, kernelrun.ErrInterrupted)
			require.ErrorIs(t, err, context.Canceled)
		})
	}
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
