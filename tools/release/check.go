package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/spf13/cobra"

	"go.saifmahmud.name/pkg/tools/release/check"
	"go.saifmahmud.name/pkg/tools/release/gorelease"
	"go.saifmahmud.name/pkg/tools/release/licence"
	"go.saifmahmud.name/pkg/tools/release/report"
)

func newCheckCommand() *cobra.Command {
	var (
		base, goreleasePath string
		jobs, goreleaseMiB  *int
	)

	cmd := &cobra.Command{
		Use:   "check",
		Short: "Check changed modules' versions, their dependencies' licences and the repository invariants",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			repo, ws, err := open(cmd.Context())
			if err != nil {
				return err
			}

			r, err := check.Run(cmd.Context(), check.Options{
				Repo:      repo,
				Workspace: ws,
				Base:      base,
				Jobs:      *jobs,
				Gorelease: goreleaseRunner(goreleasePath, *goreleaseMiB),
				Licences:  licence.GoList{}.List,
			})
			if err != nil {
				return err
			}

			w := report.New(cmd.OutOrStdout(), os.Getenv)
			w.Summary(r.Markdown())
			w.Errors(r.Problems)

			if r.Failed() {
				return errCheckFailed
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&base, "base", "origin/main", "the pull request's base branch")
	cmd.Flags().StringVar(&goreleasePath, "gorelease", "gorelease",
		"the gorelease binary, by default the one on PATH, which mise.toml pins")

	jobs = jobsFlag(cmd, "how many modules to check at once")
	goreleaseMiB = goreleaseMemoryFlag(cmd, "the resident memory, in MiB, past which a module's gorelease run is "+
		"stopped and the module fails")

	return cmd
}

// goreleaseRunner returns check.Options.Gorelease: a Runner for the gorelease executable named by path, a name looked
// up on PATH or a path, capped at memoryMiB. The path is made absolute, since gorelease runs in each module's
// directory.
func goreleaseRunner(path string, memoryMiB int) func(context.Context) (gorelease.Runner, error) {
	return func(context.Context) (gorelease.Runner, error) {
		bin, err := exec.LookPath(path)
		if err != nil {
			return gorelease.Runner{}, fmt.Errorf("finding gorelease: %w", err)
		}

		if bin, err = filepath.Abs(bin); err != nil {
			return gorelease.Runner{}, fmt.Errorf("resolving gorelease: %w", err)
		}

		return gorelease.Runner{
			Path:        bin,
			MemoryLimit: uint64(memoryMiB) << 20, //nolint:gosec // The flag only takes values from 1 up.
		}, nil
	}
}
