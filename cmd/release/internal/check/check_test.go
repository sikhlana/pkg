package check_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cmd/release/internal/check"
	"go.saifmahmud.name/pkg/cmd/release/internal/fixture"
	"go.saifmahmud.name/pkg/cmd/release/internal/git"
	"go.saifmahmud.name/pkg/cmd/release/internal/gorelease"
	"go.saifmahmud.name/pkg/cmd/release/internal/licence"
	"go.saifmahmud.name/pkg/cmd/release/internal/report"
	"go.saifmahmud.name/pkg/cmd/release/internal/workspace"
)

var errBuild = errors.New("building gorelease failed")

// setup returns a repository with logger at 0.3.0 committed on main and checked out on a feature branch.
func setup(t *testing.T) fixture.Repo {
	t.Helper()

	f := fixture.New(t)
	f.AddModule("logger", "0.3.0")
	f.Commit("Add logger")
	f.Git("switch", "--quiet", "--create", "feature")

	return f
}

// run commits the working tree and checks the branch against main, without the API comparison.
func run(t *testing.T, f fixture.Repo) check.Report {
	t.Helper()

	f.Commit("Change")

	repo, err := git.Open(t.Context(), f.Root)
	require.NoError(t, err)

	ws, err := workspace.Load(f.Root)
	require.NoError(t, err)

	r, err := check.Run(t.Context(), check.Options{Repo: repo, Workspace: ws, Base: "main", Jobs: 4})
	require.NoError(t, err)

	return r
}

// runLicences commits the working tree and checks the branch against main one module at a time, listing dependencies
// with list, without the API comparison.
func runLicences(t *testing.T, f fixture.Repo, list licence.Lister) check.Report {
	t.Helper()

	f.Commit("Change")

	repo, err := git.Open(t.Context(), f.Root)
	require.NoError(t, err)

	ws, err := workspace.Load(f.Root)
	require.NoError(t, err)

	r, err := check.Run(t.Context(), check.Options{Repo: repo, Workspace: ws, Base: "main", Licences: list})
	require.NoError(t, err)

	return r
}

func messages(r check.Report) []string {
	var out []string

	for _, p := range r.Problems {
		out = append(out, p.Message)
	}

	return out
}

func TestMissingVersion(t *testing.T) {
	f := setup(t)
	f.Remove("logger/VERSION")

	r := run(t, f)

	assert.Equal(t, []report.Problem{{
		File: "logger/VERSION", Module: "logger", Message: "logger has no VERSION file",
	}}, r.Problems)
	assert.True(t, r.Failed())
}

func TestMalformedVersion(t *testing.T) {
	for _, value := range []string{"v0.2.0", "0.2"} {
		t.Run(value, func(t *testing.T) {
			f := setup(t)
			f.Write("logger/VERSION", value+"\n")

			r := run(t, f)

			require.Len(t, r.Problems, 1)
			assert.Equal(t, "logger/VERSION", r.Problems[0].File)
			assert.Contains(t, r.Problems[0].Message, "logger/VERSION")
			assert.Contains(t, r.Problems[0].Message, `"`+value+`"`)
		})
	}
}

func TestChangeWithoutBump(t *testing.T) {
	f := setup(t)
	f.Write("logger/README.md", "# logger, reworded\n")

	r := run(t, f)

	assert.Equal(t, []report.Problem{{
		File:    "logger/VERSION",
		Module:  "logger",
		Message: "logger changed without a VERSION bump: still 0.3.0, as on main",
	}}, r.Problems)
}

func TestVersionMovesBackwards(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "0.2.9\n")

	r := run(t, f)

	assert.Equal(t, []string{"logger VERSION 0.2.9 is not newer than 0.3.0 on main"}, messages(r))
}

func TestVersionBumped(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "0.3.1\n")

	r := run(t, f)

	assert.False(t, r.Failed())
	assert.Equal(t, []check.Module{{Dir: "logger", BaseVersion: "0.3.0", Version: "0.3.1"}}, r.Modules)
}

func TestNewModuleAtFirstVersion(t *testing.T) {
	f := setup(t)
	f.AddModule("metrics", "0.1.0")

	r := run(t, f)

	assert.False(t, r.Failed())
	assert.Equal(t, []check.Module{{Dir: "metrics", New: true, Version: "0.1.0"}}, r.Modules)
}

func TestNewModuleSkipsAhead(t *testing.T) {
	f := setup(t)
	f.AddModule("metrics", "0.2.0")

	r := run(t, f)

	assert.Equal(t, []string{"metrics is new, and a new module starts at 0.1.0, not 0.2.0"}, messages(r))
}

func TestTagAlreadyTaken(t *testing.T) {
	f := setup(t)
	f.Tag("logger/v0.3.1")
	f.Write("logger/VERSION", "0.3.1\n")

	r := run(t, f)

	assert.Equal(t, []report.Problem{{
		File: "logger/VERSION", Module: "logger", Message: "the tag logger/v0.3.1 already exists",
	}}, r.Problems)
}

func TestRootConfigurationNeedsNoBump(t *testing.T) {
	f := setup(t)
	f.Write(".golangci.yml", "version: \"2\"\n")

	r := run(t, f)

	assert.False(t, r.Failed())
	assert.Empty(t, r.Modules)
	assert.Contains(t, r.Markdown(), "No library module changed.")
}

func TestMakefileOnlyNeedsNoBump(t *testing.T) {
	f := setup(t)
	f.Write("logger/Makefile", fixture.Makefile+"\nextra:\n\ttrue\n")

	r := run(t, f)

	assert.False(t, r.Failed())
	assert.Empty(t, r.Modules)
}

func TestMakefileBesideACodeChangeNeedsABump(t *testing.T) {
	f := setup(t)
	f.Write("logger/Makefile", fixture.Makefile+"\nextra:\n\ttrue\n")
	f.Write("logger/logger.go", "package logger\n\n// Hello says hi.\nfunc Hello() string { return \"hi\" }\n")

	r := run(t, f)

	assert.Equal(t, []string{"logger changed without a VERSION bump: still 0.3.0, as on main"}, messages(r))
}

func TestInvariantsRunWhateverChanged(t *testing.T) {
	f := setup(t)
	f.Commit("Nothing")
	f.Write("cache/go.mod", "module "+fixture.ModulePrefix+"/cache\n\ngo 1.27\n")
	f.Write("docs/notes.md", "notes\n")

	r := run(t, f)

	assert.Empty(t, r.Modules)
	assert.Equal(t, []string{"cache has a go.mod but isn't registered in go.work"}, messages(r))
	assert.Contains(t, r.Markdown(), "### Repository\n\n- cache has a go.mod but isn't registered in go.work\n")
}

func TestMixedResults(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "0.3.1\n")
	f.AddModule("metrics", "0.2.0")

	r := run(t, f)

	assert.True(t, r.Failed())

	summary := r.Markdown()
	assert.Contains(t, summary, "| logger | 0.3.0 | 0.3.1 | pass |\n")
	assert.Contains(t, summary,
		"| metrics | new | 0.2.0 | fail: metrics is new, and a new module starts at 0.1.0, not 0.2.0 |\n")

	var out bytes.Buffer

	env := map[string]string{"GITHUB_ACTIONS": "true"}

	report.New(&out, func(k string) string { return env[k] }).Errors(r.Problems)
	assert.Equal(t,
		"::error file=metrics/VERSION::metrics is new, and a new module starts at 0.1.0, not 0.2.0\n",
		out.String())
}

func TestChangedModuleInvariantShowsInItsRow(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "0.3.1\n")
	f.Remove("logger/README.md")

	r := run(t, f)

	summary := r.Markdown()
	assert.Contains(t, summary, "| logger | 0.3.0 | 0.3.1 | fail: logger has no README.md |\n")
	assert.NotContains(t, summary, "### Repository")
}

// TestMarkdownShowsEachProblemsDetail checks the report says why a listing or a stopped comparison failed, since outside
// GitHub Actions no annotation does, and prints a comparison's own report once.
func TestMarkdownShowsEachProblemsDetail(t *testing.T) {
	r := check.Report{
		Base: "main",
		Modules: []check.Module{
			{Dir: "kernel", BaseVersion: "0.2.0", Version: "0.2.1", APIBase: "v0.2.0", APIReport: "comparing kernel"},
			{Dir: "logger", BaseVersion: "0.3.0", Version: "0.3.1"},
		},
		Problems: []report.Problem{
			{
				File:    "tools/gen/go.mod",
				Message: "listing tools/gen's dependencies failed",
				Detail:  "no such host",
			},
			{File: "kernel/go.mod", Module: "kernel", Message: "the comparison failed", Detail: "comparing kernel"},
			{
				File:    "logger/go.mod",
				Module:  "logger",
				Message: "listing logger's dependencies failed",
				Detail:  "no go.sum entry",
			},
			{File: "logger/VERSION", Module: "logger", Message: "logger needs a higher version"},
		},
	}

	summary := r.Markdown()

	assert.Contains(t, summary, "\n<details><summary>tools/gen/go.mod: listing tools/gen's dependencies failed"+
		"</summary>\n\n```text\nno such host\n```\n\n</details>\n")
	assert.Contains(t, summary, "\n<details><summary>logger/go.mod: listing logger's dependencies failed</summary>\n\n"+
		"```text\nno go.sum entry\n```\n\n</details>\n")
	assert.Equal(t, 1, strings.Count(summary, "comparing kernel"), "a comparison's report is printed once")
	assert.Equal(t, 3, strings.Count(summary, "<details>"), "a problem without a detail has no block")
}

func TestMajorMismatch(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "2.0.0\n")

	r := run(t, f)

	assert.Equal(t, []report.Problem{{
		File:   "logger/VERSION",
		Module: "logger",
		Message: "logger VERSION 2.0.0 is a v2, but module path " + fixture.ModulePrefix +
			"/logger only takes v0 and v1 versions; v2 lives in logger/v2",
	}}, r.Problems)
}

func TestNewMajorVersionDirectory(t *testing.T) {
	f := setup(t)
	f.Tag("logger/v1.4.0")
	f.AddModule("logger/v2", "2.0.0")

	r := run(t, f)

	assert.False(t, r.Failed(), messages(r))
	assert.Equal(t, []check.Module{{Dir: "logger/v2", New: true, Version: "2.0.0"}}, r.Modules,
		"logger's own v1.4.0 doesn't make logger/v2 a released module")
}

func TestNewMajorVersionDirectoryAtTheWrongMajor(t *testing.T) {
	f := setup(t)
	f.AddModule("logger/v2", "0.1.0")

	r := run(t, f)

	assert.Equal(t, []string{
		"logger/v2 VERSION 0.1.0 is a v0, but module path " + fixture.ModulePrefix + "/logger/v2 only takes v2 versions",
	}, messages(r))
}

// restored returns a repository where metrics was released at 0.5.0, then removed from main, checked out on a feature
// branch that restores it at v.
func restored(t *testing.T, v string) fixture.Repo {
	t.Helper()

	f := fixture.New(t)
	f.AddModule("metrics", "0.5.0")
	f.Commit("Add metrics")
	f.Tag("metrics/v0.5.0")
	f.Remove("metrics")
	f.Unuse("metrics")
	f.Commit("Remove metrics")
	f.Git("switch", "--quiet", "--create", "feature")
	f.AddModule("metrics", v)

	return f
}

func TestRestoredModuleContinuesFromItsLastRelease(t *testing.T) {
	r := run(t, restored(t, "0.6.0"))

	assert.False(t, r.Failed(), messages(r))
	assert.Equal(t, []check.Module{
		{Dir: "metrics", Restored: true, BaseVersion: "0.5.0", Version: "0.6.0", LastRelease: "0.5.0"},
	}, r.Modules)
	assert.Contains(t, r.Markdown(), "| metrics | 0.5.0 (last release) | 0.6.0 | pass |\n")
}

func TestRestoredModuleCantReuseAVersion(t *testing.T) {
	r := run(t, restored(t, "0.5.0"))

	assert.Equal(t, []string{
		"metrics was released up to 0.5.0 before it was removed, so VERSION must be newer, not 0.5.0",
	}, messages(r), "one problem: no redundant 'tag already exists'")
}

func TestVersionRuleFailureSkipsTheTagCheck(t *testing.T) {
	f := setup(t)
	f.Tag("logger/v0.3.0")
	f.Write("logger/README.md", "# logger, reworded\n")

	r := run(t, f)

	assert.Equal(t, []string{"logger changed without a VERSION bump: still 0.3.0, as on main"}, messages(r))
}

func TestEveryModuleThatCantBeCheckedIsReported(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "0.3.1\n")
	f.AddModule("metrics", "0.1.0")
	f.Commit("Change")

	repo, err := git.Open(t.Context(), f.Root)
	require.NoError(t, err)

	ws, err := workspace.Load(f.Root)
	require.NoError(t, err)

	var builds atomic.Int64

	r, err := check.Run(t.Context(), check.Options{
		Repo:      repo,
		Workspace: ws,
		Base:      "main",
		Jobs:      2,
		Gorelease: func(context.Context) (gorelease.Runner, error) {
			builds.Add(1)
			return gorelease.Runner{}, errBuild
		},
	})

	require.ErrorIs(t, err, errBuild)
	require.ErrorContains(t, err, "checking logger: "+errBuild.Error())
	require.ErrorContains(t, err, "checking metrics: "+errBuild.Error())
	assert.Equal(t, check.Report{}, r)
	assert.Equal(t, int64(1), builds.Load(), "gorelease is built once, whichever module needs it first")
}

func TestLicencesOfChangedModulesAndEveryTool(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.3.0")
	f.AddModule("metrics", "0.1.0")
	f.Write("tools/gen/go.mod", goMod(fixture.ModulePrefix+"/tools/gen"))
	f.Write("tools/vet/go.mod", goMod(fixture.ModulePrefix+"/tools/vet"))
	f.Commit("Add modules and tools")
	f.Git("switch", "--quiet", "--create", "feature")
	f.Write("logger/VERSION", "0.3.1\n")
	f.Commit("Change")

	repo, err := git.Open(t.Context(), f.Root)
	require.NoError(t, err)

	ws, err := workspace.Load(f.Root)
	require.NoError(t, err)

	var (
		mu     sync.Mutex
		listed []string
	)

	r, err := check.Run(t.Context(), check.Options{
		Repo:      repo,
		Workspace: ws,
		Base:      "main",
		Jobs:      2,
		Licences: func(_ context.Context, dir string) ([]licence.Dependency, error) {
			mu.Lock()
			defer mu.Unlock()

			listed = append(listed, dir)

			return nil, errors.New("no network")
		},
	})
	require.NoError(t, err)

	slices.Sort(listed)
	assert.Equal(t, []string{
		filepath.Join(f.Root, "logger"),
		filepath.Join(f.Root, "tools", "gen"),
		filepath.Join(f.Root, "tools", "vet"),
	}, listed)
	assert.Equal(t, []report.Problem{
		{
			File:    "logger/go.mod",
			Module:  "logger",
			Message: "listing logger's dependencies failed",
			Detail:  "no network",
		},
		{File: "tools/gen/go.mod", Message: "listing tools/gen's dependencies failed", Detail: "no network"},
		{File: "tools/vet/go.mod", Message: "listing tools/vet's dependencies failed", Detail: "no network"},
	}, r.Problems)
}

// A tool's dependency with a licence that isn't accepted fails a pull request that changes only a library module.
func TestToolWithARejectedLicence(t *testing.T) {
	gpl, err := os.ReadFile(filepath.Join("..", "licence", "testdata", "GPL-3.0.txt"))
	require.NoError(t, err)

	dep := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dep, "LICENSE"), gpl, 0o600))

	f := setup(t)
	f.Write("tools/gen/go.mod", goMod(fixture.ModulePrefix+"/tools/gen"))
	f.Commit("Add tools/gen")
	f.Git("branch", "--force", "main")
	f.Write("logger/VERSION", "0.3.1\n")

	r := runLicences(t, f, func(_ context.Context, dir string) ([]licence.Dependency, error) {
		if dir != filepath.Join(f.Root, "tools", "gen") {
			return nil, nil
		}

		return []licence.Dependency{{Path: "example.com/gpl", Version: "v1.2.0", Dir: dep}}, nil
	})

	assert.Equal(t, []report.Problem{{
		File:    "tools/gen/go.mod",
		Message: "tools/gen builds example.com/gpl v1.2.0, licensed GPL-3.0, which isn't an accepted licence",
	}}, r.Problems)
	assert.True(t, r.Failed())
}

func TestLicencesWithoutATools(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "0.3.1\n")

	require.NoDirExists(t, filepath.Join(f.Root, "tools"))

	var listed []string

	r := runLicences(t, f, func(_ context.Context, dir string) ([]licence.Dependency, error) {
		listed = append(listed, dir)

		return nil, nil
	})

	assert.Equal(t, []string{filepath.Join(f.Root, "logger")}, listed)
	assert.False(t, r.Failed(), messages(r))
}

func TestLicencesSkippedWhenAModuleCantBeChecked(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "0.3.1\n")
	f.Commit("Change")

	repo, err := git.Open(t.Context(), f.Root)
	require.NoError(t, err)

	ws, err := workspace.Load(f.Root)
	require.NoError(t, err)

	var listed atomic.Int64

	_, err = check.Run(t.Context(), check.Options{
		Repo:      repo,
		Workspace: ws,
		Base:      "main",
		Gorelease: func(context.Context) (gorelease.Runner, error) {
			return gorelease.Runner{}, errBuild
		},
		Licences: func(context.Context, string) ([]licence.Dependency, error) {
			listed.Add(1)
			return nil, nil
		},
	})

	require.ErrorIs(t, err, errBuild)
	assert.Zero(t, listed.Load(), "the licence pass doesn't run once a module couldn't be checked")
}

// oldPrefix is the repository path fixture modules were released under before a rename.
const oldPrefix = "github.com/release-fixture/old"

func goMod(path string) string {
	return fmt.Sprintf("module %s\n\ngo %s\n", path, fixture.GoVersion)
}

func TestReleasedPath(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.3.0")
	f.Write("logger/go.mod", goMod(oldPrefix+"/logger"))
	f.AddModule("kernel", "0.1.0")
	f.AddModule("metrics", "0.1.0")
	f.Commit("Release")
	f.Tag("logger/v0.3.0")
	f.Tag("kernel/v0.1.0")
	f.Write("logger/go.mod", goMod(fixture.ModulePrefix+"/logger"))
	f.Commit("Rename logger")

	repo, err := git.Open(t.Context(), f.Root)
	require.NoError(t, err)

	ws, err := workspace.Load(f.Root)
	require.NoError(t, err)

	type want struct{ version, path, renamedFrom string }

	got := map[string]want{}

	for _, m := range ws.Modules {
		version, path, renamedFrom, lookupErr := check.Released(t.Context(), repo, m)
		require.NoError(t, lookupErr)

		got[m.Dir] = want{version, path, renamedFrom}
	}

	assert.Equal(t, map[string]want{
		"logger":  {"v0.3.0", oldPrefix + "/logger", oldPrefix + "/logger"},
		"kernel":  {"v0.1.0", fixture.ModulePrefix + "/kernel", ""},
		"metrics": {"", "", ""},
	}, got)
}

// renamed returns a repository whose go command fetches fixture modules locally, with logger released at 0.3.0 under
// oldPrefix and kernel at 0.1.0 on main, checked out on a feature branch that moves logger to the repository's path at
// VERSION v.
func renamed(t *testing.T, v string) fixture.Repo {
	t.Helper()

	f := fixture.New(t)
	f.ServeModules()
	f.AddModule("logger", "0.3.0")
	f.Write("logger/go.mod", goMod(oldPrefix+"/logger"))
	f.AddModule("kernel", "0.1.0")
	f.Commit("Release")
	f.Tag("logger/v0.3.0")
	f.Tag("kernel/v0.1.0")
	f.Git("switch", "--quiet", "--create", "feature")
	f.Write("logger/go.mod", goMod(fixture.ModulePrefix+"/logger"))
	f.Write("logger/VERSION", v+"\n")

	return f
}

func TestNotYetRenamedModulePasses(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.3.0")
	f.Write("logger/go.mod", goMod(oldPrefix+"/logger"))
	f.Commit("Release")
	f.Tag("logger/v0.3.0")
	f.Git("switch", "--quiet", "--create", "feature")
	f.Write("logger/README.md", "# logger, reworded\n")
	f.Write("logger/VERSION", "0.3.1\n")

	r := run(t, f)

	assert.False(t, r.Failed(), messages(r))
	assert.Equal(
		t,
		[]check.Module{{Dir: "logger", BaseVersion: "0.3.0", Version: "0.3.1", LastRelease: "0.3.0"}},
		r.Modules,
	)
}

// Mid-move, logger still declares the path it was released under; a sibling requiring it there doesn't fail the
// licence pass for want of a licence file.
func TestLicencesSkipReleasedPaths(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.3.0")
	f.Write("logger/go.mod", goMod(oldPrefix+"/logger"))
	f.Commit("Release")
	f.Tag("logger/v0.3.0")
	f.Git("switch", "--quiet", "--create", "feature")
	f.Write("logger/VERSION", "0.3.1\n")
	f.Commit("Change")

	repo, err := git.Open(t.Context(), f.Root)
	require.NoError(t, err)

	ws, err := workspace.Load(f.Root)
	require.NoError(t, err)

	noLicence := t.TempDir()

	r, err := check.Run(t.Context(), check.Options{
		Repo:      repo,
		Workspace: ws,
		Base:      "main",
		Licences: func(context.Context, string) ([]licence.Dependency, error) {
			return []licence.Dependency{{Path: oldPrefix + "/logger", Version: "v0.3.0", Dir: noLicence}}, nil
		},
	})
	require.NoError(t, err)

	assert.Empty(t, r.Problems)
}

func TestRenamedWithoutABump(t *testing.T) {
	r := run(t, renamed(t, "0.3.0"))

	assert.Equal(t, []string{"logger changed without a VERSION bump: still 0.3.0, as on main"}, messages(r))
}

func TestRenamedModuleMarkdown(t *testing.T) {
	r := run(t, renamed(t, "0.3.1"))

	assert.False(t, r.Failed(), messages(r))
	assert.Equal(t, []check.Module{{
		Dir:         "logger",
		BaseVersion: "0.3.0",
		Version:     "0.3.1",
		LastRelease: "0.3.0",
		RenamedFrom: oldPrefix + "/logger",
	}}, r.Modules)
	assert.Contains(t, r.Markdown(), "| logger | 0.3.0 (renamed from "+oldPrefix+"/logger) | 0.3.1 | pass |\n")
}

// released returns a repository whose go command fetches fixture modules locally, with logger released at v on main,
// checked out on a feature branch.
func released(t *testing.T, v string) fixture.Repo {
	t.Helper()

	f := fixture.New(t)
	f.ServeModules()
	f.AddModule("logger", v)
	f.Commit("Release logger")
	f.Tag("logger/v" + v)
	f.Git("switch", "--quiet", "--create", "feature")

	return f
}

// releasedWithKernel returns a fixture with logger released at 0.3.0, holding files besides its own, and kernel at
// 0.1.0, on a feature branch that already gives kernel a patch bump that passes.
func releasedWithKernel(t *testing.T, files map[string]string) fixture.Repo {
	t.Helper()

	f := fixture.New(t)
	f.ServeModules()
	f.AddModule("logger", "0.3.0")

	for name, content := range files {
		f.Write(name, content)
	}

	f.AddModule("kernel", "0.1.0")
	f.Commit("Release logger and kernel")
	f.Tag("logger/v0.3.0")
	f.Tag("kernel/v0.1.0")
	f.Git("switch", "--quiet", "--create", "feature")
	f.Write("kernel/README.md", "# kernel, reworded\n")
	f.Write("kernel/VERSION", "0.1.1\n")

	return f
}

// runAPI commits the working tree and checks the branch against main with the API comparison.
func runAPI(t *testing.T, f fixture.Repo, runner gorelease.Runner) check.Report {
	t.Helper()

	f.Commit("Change")

	repo, err := git.Open(t.Context(), f.Root)
	require.NoError(t, err)

	ws, err := workspace.Load(f.Root)
	require.NoError(t, err)

	r, err := check.Run(t.Context(), check.Options{
		Repo:      repo,
		Workspace: ws,
		Base:      "main",
		Gorelease: func(context.Context) (gorelease.Runner, error) { return runner, nil },
		Jobs:      4,
	})
	require.NoError(t, err)

	return r
}

func loggerSource(exports ...string) string {
	var b strings.Builder

	b.WriteString("package logger\n")

	for _, name := range exports {
		fmt.Fprintf(&b, "\n// %s says hello.\nfunc %s() string { return \"hello\" }\n", name, name)
	}

	return b.String()
}

func TestAPIMinimum(t *testing.T) {
	if testing.Short() {
		t.Skip("runs gorelease")
	}

	// The gorelease mise.toml pins. Missing, the test fails rather than skips, so CI can't lose it unnoticed.
	goreleasePath, err := exec.LookPath("gorelease")
	require.NoError(t, err, "install mise.toml's tools: mise install")

	runner := gorelease.Runner{Path: goreleasePath}

	t.Run("no API change", func(t *testing.T) {
		f := released(t, "0.3.0")
		f.Write("logger/README.md", "# logger, reworded\n")
		f.Write("logger/VERSION", "0.3.1\n")

		r := runAPI(t, f, runner)

		assert.Empty(t, r.Problems)
		require.Len(t, r.Modules, 1)
		assert.Equal(t, "v0.3.0", r.Modules[0].APIBase)
		assert.Contains(t, r.Modules[0].APIReport, "Suggested version: v0.3.1")
	})

	t.Run("new export with a patch bump", func(t *testing.T) {
		f := released(t, "0.3.0")
		f.Write("logger/logger.go", loggerSource("Hello", "Goodbye"))
		f.Write("logger/VERSION", "0.3.1\n")

		r := runAPI(t, f, runner)

		assert.Equal(
			t,
			[]string{"logger's API changes since v0.3.0 need at least 0.4.0, but VERSION is 0.3.1"},
			messages(r),
		)
		assert.Equal(t, "logger/VERSION", r.Problems[0].File)
	})

	t.Run("breaking change before 1.0", func(t *testing.T) {
		f := released(t, "0.3.0")
		f.Write("logger/logger.go", loggerSource())
		f.Write("logger/VERSION", "0.4.0\n")

		r := runAPI(t, f, runner)

		assert.Empty(t, r.Problems)
		assert.Contains(t, r.Markdown(), "## incompatible changes\nHello: removed")
	})

	t.Run("breaking change after 1.0", func(t *testing.T) {
		for _, v := range []string{"1.2.1", "1.3.0"} {
			t.Run(v, func(t *testing.T) {
				f := released(t, "1.2.0")
				f.Write("logger/logger.go", loggerSource())
				f.Write("logger/VERSION", v+"\n")

				r := runAPI(t, f, runner)

				assert.Equal(t, []string{
					"logger has incompatible API changes since v1.2.0, which need a new major module path (logger/v2)",
				}, messages(r))
				assert.Equal(t, "logger/go.mod", r.Problems[0].File)
			})
		}
	})

	t.Run("breaking change after 1.0, VERSION 2.0.0 in place", func(t *testing.T) {
		f := released(t, "1.2.0")
		f.Write("logger/logger.go", loggerSource())
		f.Write("logger/VERSION", "2.0.0\n")

		r := runAPI(t, f, runner)

		require.Len(t, r.Problems, 1)
		assert.Contains(t, r.Problems[0].Message, "v2 lives in logger/v2")
		assert.Empty(t, r.Modules[0].APIReport, "the major check fails before gorelease runs")
	})

	t.Run("new major version directory", func(t *testing.T) {
		f := released(t, "1.2.0")
		f.AddModule("logger/v2", "2.0.0")

		r := runAPI(t, f, runner)

		assert.Empty(t, r.Problems)
		require.Len(t, r.Modules, 1)
		assert.Equal(t, gorelease.BaseNone, r.Modules[0].APIBase)
		assert.Contains(t, r.Modules[0].APIReport, "Suggested version: v2.0.0 (with tag logger/v2.0.0)")
	})

	t.Run("unpublished sibling requirement", func(t *testing.T) {
		f := released(t, "0.3.0")
		f.Git("switch", "--quiet", "main")
		f.AddModule("kernel", "0.1.0")
		f.Commit("Release kernel")
		f.Tag("kernel/v0.1.0")
		f.Git("switch", "--quiet", "--force-create", "feature")
		f.Write("logger/go.mod", fmt.Sprintf(
			"module %s/logger\n\ngo 1.27\n\nrequire %s/kernel v0.2.0\n", fixture.ModulePrefix, fixture.ModulePrefix))
		f.Write("logger/logger.go", fmt.Sprintf(
			"package logger\n\nimport %q\n\n// Hello says hello.\nfunc Hello() string { return kernel.Hello() }\n",
			fixture.ModulePrefix+"/kernel"))
		f.Write("logger/VERSION", "0.3.1\n")

		r := runAPI(t, f, runner)

		require.Len(t, r.Problems, 1)
		assert.Equal(t, "logger/go.mod", r.Problems[0].File)
		assert.Equal(t, "the API comparison against v0.3.0 failed", r.Problems[0].Message)
		assert.Contains(t, r.Problems[0].Detail, "kernel@v0.2.0")
	})

	t.Run("the comparison itself fails", func(t *testing.T) {
		f := released(t, "0.3.0")
		f.Write("logger/broken.go", "package logger\n\nfunc broken() { undefined() }\n")
		f.Write("logger/VERSION", "0.3.1\n")

		r := runAPI(t, f, runner)

		require.Len(t, r.Problems, 1)
		assert.Equal(t, "the API comparison against v0.3.0 failed", r.Problems[0].Message)
		assert.Contains(t, r.Problems[0].Detail, "undefined: undefined")
		assert.Contains(t, r.Markdown(), "undefined: undefined")
	})

	t.Run("renamed with a patch bump", func(t *testing.T) {
		r := runAPI(t, renamed(t, "0.3.1"), runner)

		assert.Empty(t, r.Problems)
		require.Len(t, r.Modules, 1)
		assert.Equal(t, gorelease.BaseNone, r.Modules[0].APIBase)
		assert.Contains(t, r.Modules[0].APIReport, "Suggested version: v0.1.0")
	})

	t.Run("renamed with an unpublished sibling", func(t *testing.T) {
		f := renamed(t, "0.3.1")
		f.Write("logger/go.mod", fmt.Sprintf(
			"module %s/logger\n\ngo %s\n\nrequire %s/kernel v0.2.0\n",
			fixture.ModulePrefix, fixture.GoVersion, fixture.ModulePrefix))
		f.Write("logger/logger.go", fmt.Sprintf(
			"package logger\n\nimport %q\n\n// Hello says hello.\nfunc Hello() string { return kernel.Hello() }\n",
			fixture.ModulePrefix+"/kernel"))

		r := runAPI(t, f, runner)

		require.Len(t, r.Problems, 1)
		assert.Equal(t, "logger/go.mod", r.Problems[0].File)
		assert.Equal(t, "the API comparison against none failed", r.Problems[0].Message)
		assert.Contains(t, r.Problems[0].Detail, "kernel@v0.2.0")
	})

	t.Run("generic method returning its own type", func(t *testing.T) {
		// x/exp/apidiff before golang/go#83666's fix recursed without bound on this shape, which it only compares
		// when both sides have the method; the pinned version must compare it like any other.
		const paginator = "package logger\n\n// Page is a page of items.\ntype Page[T any] struct{ Items []T }\n\n" +
			"// Map maps the items.\nfunc (p Page[T]) Map[U any](fn func(T) U) Page[U] {\n" +
			"\tout := make([]U, len(p.Items))\n\n\tfor i, v := range p.Items {\n\t\tout[i] = fn(v)\n\t}\n\n" +
			"\treturn Page[U]{Items: out}\n}\n"

		f := releasedWithKernel(t, map[string]string{"logger/page.go": paginator})
		f.Write("logger/logger.go", loggerSource("Hello", "Goodbye"))
		f.Write("logger/VERSION", "0.4.0\n")

		capped := runner
		capped.MemoryLimit = 256 << 20

		start := time.Now()
		r := runAPI(t, f, capped)

		assert.Less(t, time.Since(start), time.Minute)
		assert.Empty(t, r.Problems)
		assert.False(t, r.Failed())
	})

	t.Run("comparison past the memory limit", func(t *testing.T) {
		f := releasedWithKernel(t, nil)
		f.Write("logger/README.md", "# logger, reworded\n")
		f.Write("logger/VERSION", "0.3.1\n")

		// logger's stand-in outlives the first poll, which a one-byte cap always trips. kernel's usually exits first,
		// but may not under load, so kernel's outcome isn't asserted; the time-limit subtest covers the other module.
		bin := filepath.Join(t.TempDir(), "gorelease")
		require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\n"+
			"case \"$(pwd)\" in */logger) echo 'comparing'; exec sleep 30;; esac\n"+
			"echo 'Suggested version: v0.1.1'\n"), 0o700))

		r := runAPI(t, f, gorelease.Runner{Path: bin, Timeout: 20 * time.Second, MemoryLimit: 1})

		require.Len(t, r.Modules, 2, "both modules are still reported")
		assert.True(t, r.Failed())

		i := slices.IndexFunc(r.Problems, func(p report.Problem) bool { return p.Module == "logger" })
		require.NotEqual(t, -1, i, "logger's comparison was stopped")

		p := r.Problems[i]
		assert.Equal(t, "logger/go.mod", p.File)
		assert.Contains(t, p.Message, "logger's API comparison was stopped: gorelease exceeded its memory limit of")
		assert.Contains(t, p.Message, "check the gorelease that mise.toml pins")
		assert.NotContains(t, p.Message, f.Root, "the message names the module, not the checkout")
	})

	t.Run("comparison past the time limit", func(t *testing.T) {
		f := releasedWithKernel(t, nil)
		f.Write("logger/README.md", "# logger, reworded\n")
		f.Write("logger/VERSION", "0.3.1\n")

		bin := filepath.Join(t.TempDir(), "gorelease")
		require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\n"+
			"case \"$(pwd)\" in */logger) echo 'fetching'; exec sleep 30;; esac\n"+
			"echo 'Suggested version: v0.1.1'\n"), 0o700))

		r := runAPI(t, f, gorelease.Runner{Path: bin, Timeout: time.Second})

		require.Len(t, r.Modules, 2)
		require.Len(t, r.Problems, 1)
		assert.Equal(t, "logger", r.Problems[0].Module)
		assert.Equal(t, "logger/go.mod", r.Problems[0].File)
		assert.Contains(t, r.Problems[0].Message, "logger's API comparison was stopped: gorelease timed out after 1s")
		assert.Equal(t, "fetching", r.Problems[0].Detail)
		assert.True(t, r.Failed())

		kernel := slices.IndexFunc(r.Modules, func(m check.Module) bool { return m.Dir == "kernel" })
		require.NotEqual(t, -1, kernel, "kernel is still checked and reported")
		assert.Contains(t, r.Modules[kernel].APIReport, "Suggested version: v0.1.1")
	})

	t.Run("module with no release", func(t *testing.T) {
		f := released(t, "0.3.0")
		f.AddModule("metrics", "0.1.0")

		r := runAPI(t, f, runner)

		assert.Empty(t, r.Problems)
		require.Len(t, r.Modules, 1)
		assert.Equal(t, gorelease.BaseNone, r.Modules[0].APIBase)
	})
}
