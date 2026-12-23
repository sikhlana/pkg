package check

import (
	"context"

	"go.saifmahmud.name/pkg/tools/release/internal/git"
	"go.saifmahmud.name/pkg/tools/release/internal/workspace"
)

// Released returns m's last release version, the module path its go.mod declared there, and the path m was renamed
// from.
func Released(ctx context.Context, repo git.Repo, m workspace.Module) (string, string, string, error) {
	c := checker{opts: Options{Repo: repo}}

	r, err := c.lastRelease(ctx, m)

	return r.version, r.path, r.renamedFrom(m), err
}

var GoreleaseRunner = goreleaseRunner
