package licence_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/tools/release/internal/licence"
	"go.saifmahmud.name/pkg/tools/release/internal/report"
)

const repoPath = "example.com/pkg"

// fakeLister lists, for each target directory, its dependencies or an error.
type fakeLister map[string]listing

type listing struct {
	deps []licence.Dependency
	err  error
}

func (f fakeLister) list(_ context.Context, dir string) ([]licence.Dependency, error) {
	l, ok := f[dir]

	if !ok {
		return nil, errors.New("unexpected directory " + dir)
	}

	return l.deps, l.err
}

func TestCheckReportsAgainstTheLibraryModule(t *testing.T) {
	gpl := moduleDir(t, map[string]string{"LICENSE": text(t, "GPL-3.0")})
	none := moduleDir(t, map[string]string{"README.md": "# none\n"})
	mit := moduleDir(t, map[string]string{"LICENSE": text(t, "MIT")})

	problems, err := licence.Check(t.Context(), licence.Options{
		RepoPath: repoPath,
		List: fakeLister{"/repo/logger": {deps: []licence.Dependency{
			{Path: "example.com/mit", Version: "v1.0.0", Dir: mit},
			{Path: "example.com/gpl", Version: "v1.2.0", Dir: gpl},
			{Path: "example.com/none", Version: "v0.1.0", Dir: none},
		}}}.list,
	}, []licence.Target{{Dir: "/repo/logger", File: "logger/go.mod", Module: "logger"}})
	require.NoError(t, err)

	assert.Equal(t, []report.Problem{
		{
			File:    "logger/go.mod",
			Module:  "logger",
			Message: "logger builds example.com/gpl v1.2.0, licensed GPL-3.0, which isn't an accepted licence",
		},
		{
			File:    "logger/go.mod",
			Module:  "logger",
			Message: "logger builds example.com/none v0.1.0, which has no licence file, so its licence isn't recognised",
		},
	}, problems)
}

func TestCheckReportsToolingWithoutAModule(t *testing.T) {
	gpl := moduleDir(t, map[string]string{"LICENSE": text(t, "GPL-3.0")})

	problems, err := licence.Check(t.Context(), licence.Options{
		RepoPath: repoPath,
		List: fakeLister{"/repo/tools/release": {deps: []licence.Dependency{
			{Path: "example.com/gpl", Version: "v1.2.0", Dir: gpl},
		}}}.list,
	}, []licence.Target{{Dir: "/repo/tools/release", File: "tools/release/go.mod"}})
	require.NoError(t, err)

	assert.Equal(t, []report.Problem{{
		File:    "tools/release/go.mod",
		Message: "tools/release builds example.com/gpl v1.2.0, licensed GPL-3.0, which isn't an accepted licence",
	}}, problems)
}

func TestCheckSkipsTheRepositorysOwnModules(t *testing.T) {
	none := moduleDir(t, map[string]string{"README.md": "# none\n"})

	problems, err := licence.Check(t.Context(), licence.Options{
		RepoPath: repoPath,
		List: fakeLister{"/repo/logger": {deps: []licence.Dependency{
			{Path: repoPath, Version: "v0.1.0", Dir: none},
			{Path: repoPath + "/httpserver", Version: "v0.2.0", Dir: none},
			{Path: repoPath + "x", Version: "v0.3.0", Dir: none},
		}}}.list,
	}, []licence.Target{{Dir: "/repo/logger", File: "logger/go.mod", Module: "logger"}})
	require.NoError(t, err)

	assert.Equal(t, []report.Problem{{
		File:    "logger/go.mod",
		Module:  "logger",
		Message: "logger builds example.com/pkgx v0.3.0, which has no licence file, so its licence isn't recognised",
	}}, problems)
}

// A go list killed because the context ended failed for no reason of the module's, so it's an error, not a problem.
func TestCheckReturnsTheContextsErrorWhenItEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	problems, err := licence.Check(ctx, licence.Options{
		RepoPath: repoPath,
		// As the real lister reports a go list the context killed: no context error in the chain.
		List: func(context.Context, string) ([]licence.Dependency, error) {
			cancel()

			return nil, errors.New("go list for linux: signal: killed")
		},
	}, []licence.Target{{Dir: "/repo/logger", File: "logger/go.mod", Module: "logger"}})

	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "checking logger's licences")
	assert.Empty(t, problems)
}

// A module path the repository's modules were last released under is the repository's, mid-move to a new path.
func TestCheckSkipsReleasedPaths(t *testing.T) {
	none := moduleDir(t, map[string]string{"README.md": "# none\n"})

	problems, err := licence.Check(t.Context(), licence.Options{
		RepoPath:      repoPath,
		ReleasedPaths: []string{"example.com/old/logger"},
		List: fakeLister{"/repo/kernel": {deps: []licence.Dependency{
			{Path: "example.com/old/logger", Version: "v0.3.0", Dir: none},
			{Path: "example.com/old/loggerx", Version: "v0.1.0", Dir: none},
		}}}.list,
	}, []licence.Target{{Dir: "/repo/kernel", File: "kernel/go.mod", Module: "kernel"}})
	require.NoError(t, err)

	assert.Equal(t, []report.Problem{
		{
			File:    "kernel/go.mod",
			Module:  "kernel",
			Message: "kernel builds example.com/old/loggerx v0.1.0, which has no licence file, so its licence isn't recognised",
		},
	}, problems)
}

func TestCheckReportsAListingFailureAndCarriesOn(t *testing.T) {
	gpl := moduleDir(t, map[string]string{"LICENSE": text(t, "GPL-3.0")})

	problems, err := licence.Check(t.Context(), licence.Options{
		RepoPath: repoPath,
		Jobs:     2,
		List: fakeLister{
			"/repo/logger": {err: errors.New("missing go.sum entry for module providing package example.com/x")},
			"/repo/kernel": {deps: []licence.Dependency{{Path: "example.com/gpl", Version: "v1.2.0", Dir: gpl}}},
		}.list,
	}, []licence.Target{
		{Dir: "/repo/logger", File: "logger/go.mod", Module: "logger"},
		{Dir: "/repo/kernel", File: "kernel/go.mod", Module: "kernel"},
	})
	require.NoError(t, err)

	assert.Equal(t, []report.Problem{
		{
			File:    "logger/go.mod",
			Module:  "logger",
			Message: "listing logger's dependencies failed",
			Detail:  "missing go.sum entry for module providing package example.com/x",
		},
		{
			File:    "kernel/go.mod",
			Module:  "kernel",
			Message: "kernel builds example.com/gpl v1.2.0, licensed GPL-3.0, which isn't an accepted licence",
		},
	}, problems)
}
