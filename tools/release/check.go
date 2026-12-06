package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"go.saifmahmud.name/pkg/tools/release/check"
	"go.saifmahmud.name/pkg/tools/release/gorelease"
	"go.saifmahmud.name/pkg/tools/release/report"
	"go.saifmahmud.name/pkg/tools/release/workspace"
)

func newCheckCommand() *cobra.Command {
	var (
		base, goreleasePath string
		jobs, goreleaseMiB  *int
	)

	cmd := &cobra.Command{
		Use:   "check",
		Short: "Check changed modules' versions and the repository invariants",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			repo, ws, err := open(cmd.Context())
			if err != nil {
				return err
			}

			// gorelease runs in each module's directory, so a relative path would break.
			if goreleasePath != "" {
				if goreleasePath, err = filepath.Abs(goreleasePath); err != nil {
					return fmt.Errorf("resolving --gorelease: %w", err)
				}
			}

			// Where check builds gorelease when it isn't given one. Made up front, so the build, which runs on a check
			// worker, writes nothing this function reads.
			var tmp string

			if goreleasePath == "" {
				if tmp, err = os.MkdirTemp("", "release-gorelease-"); err != nil {
					return fmt.Errorf("creating temporary directory: %w", err)
				}

				defer func() { _ = os.RemoveAll(tmp) }()
			}

			r, err := check.Run(cmd.Context(), check.Options{
				Repo:      repo,
				Workspace: ws,
				Base:      base,
				Jobs:      *jobs,
				Gorelease: goreleaseRunner(
					goreleasePath,
					filepath.Join(repo.Root, filepath.FromSlash(workspace.ToolModuleDir)),
					tmp,
					*goreleaseMiB,
				),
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
	cmd.Flags().StringVar(&goreleasePath, "gorelease", "",
		"a prebuilt gorelease binary; by default check builds the version go.mod pins")

	jobs = jobsFlag(cmd, "how many modules to check at once")
	goreleaseMiB = goreleaseMemoryFlag(cmd, "the resident memory, in MiB, past which a module's gorelease run is "+
		"stopped and the module fails")

	return cmd
}

// goreleaseRunner returns check.Options.Gorelease: a Runner for the prebuilt binary at path, or for one built from
// toolDir's go.mod into tmp when path is empty, capped at memoryMiB.
func goreleaseRunner(path, toolDir, tmp string, memoryMiB int) func(context.Context) (gorelease.Runner, error) {
	return func(ctx context.Context) (gorelease.Runner, error) {
		runner := gorelease.Runner{Path: path}

		if path == "" {
			built, err := gorelease.Build(ctx, toolDir, tmp)
			if err != nil {
				return gorelease.Runner{}, err
			}

			runner = built
		}

		runner.MemoryLimit = uint64(memoryMiB) << 20 //nolint:gosec // The flag only takes values from 1 up.

		return runner, nil
	}
}
