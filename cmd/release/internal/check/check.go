// Package check verifies a pull request against the release rules: each changed library module's VERSION, its tag and
// the minimum its API change allows, the licences of the dependencies it and the tools under tools/ build, plus the
// repository invariants.
package check

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	"go.saifmahmud.name/pkg/cmd/release/internal/git"
	"go.saifmahmud.name/pkg/cmd/release/internal/gorelease"
	"go.saifmahmud.name/pkg/cmd/release/internal/licence"
	"go.saifmahmud.name/pkg/cmd/release/internal/parallel"
	"go.saifmahmud.name/pkg/cmd/release/internal/plan"
	"go.saifmahmud.name/pkg/cmd/release/internal/report"
	"go.saifmahmud.name/pkg/cmd/release/internal/version"
	"go.saifmahmud.name/pkg/cmd/release/internal/workspace"
)

// Options configures Run.
type Options struct {
	// Repo is the repository, checked out at the pull request head.
	Repo git.Repo
	// Workspace is the workspace at the pull request head.
	Workspace workspace.Workspace
	// Base is the pull request's base branch, such as origin/main.
	Base string
	// Gorelease returns the gorelease runner. Run calls it at most once, when the first module needs an API comparison,
	// with Run's context, and every module shares its result. Nil skips the comparison.
	Gorelease func(context.Context) (gorelease.Runner, error)
	// Licences lists a module's dependencies for the licence pass, [licence.Check], which classifies those of every
	// changed module and of every tool [workspace.ToolDirs] finds. Nil skips the pass.
	Licences licence.Lister
	// Jobs is how many modules Run checks at once. Zero means 1.
	Jobs int
}

// Run checks the pull request whose head opts.Repo has checked out against opts.Base. A broken rule is a Problem in the
// Report, not an error; an error means the check couldn't run. Run looks up every module's last release, then checks
// every changed module, up to opts.Jobs at once, even after one couldn't be checked, and returns every such module's
// error joined. A failed release lookup stops the run before any module is checked. When [Options.Licences] is set,
// Run then lists and classifies the dependencies of every changed module and of every tool, a pass it skips when a
// module couldn't be checked.
func Run(ctx context.Context, opts Options) (Report, error) {
	change, err := plan.Diff(ctx, opts.Repo, opts.Base)
	if err != nil {
		return Report{}, err
	}

	c := checker{opts: opts}

	if opts.Gorelease != nil {
		c.gorelease = sync.OnceValues(func() (gorelease.Runner, error) {
			return opts.Gorelease(ctx)
		})
	}

	paths, err := c.lookUpReleases(ctx)
	if err != nil {
		return Report{}, err
	}

	modules := change.Modules(opts.Workspace)
	results := parallel.Map(ctx, opts.Jobs, modules, c.check)
	r := Report{Base: opts.Base, Problems: opts.Workspace.Check(paths)}

	var errs []error

	for i, res := range results {
		if res.Err != nil {
			errs = append(errs, fmt.Errorf("checking %s: %w", modules[i].Dir, res.Err))
			continue
		}

		r.Modules = append(r.Modules, res.Value.module)
		r.Problems = append(r.Problems, res.Value.problems...)
	}

	// A module that couldn't be checked fails the run, so the licence pass would only be discarded.
	if len(errs) > 0 {
		return Report{}, errors.Join(errs...)
	}

	licences, err := c.licences(ctx, modules)
	if err != nil {
		return Report{}, err
	}

	r.Problems = append(r.Problems, licences...)

	return r, nil
}

// licences runs the licence pass over modules and the repository's tools, unless [Options.Licences] is nil.
func (c *checker) licences(ctx context.Context, modules []workspace.Module) ([]report.Problem, error) {
	if c.opts.Licences == nil {
		return nil, nil
	}

	root := c.opts.Repo.Root

	tools, err := workspace.ToolDirs(root)
	if err != nil {
		return nil, err
	}

	targets := make([]licence.Target, 0, len(modules)+len(tools))

	for _, m := range modules {
		targets = append(targets, licence.Target{
			Dir:    filepath.Join(root, filepath.FromSlash(m.Dir)),
			File:   m.File(workspace.GoModFile),
			Module: m.Dir,
		})
	}

	for _, dir := range tools {
		targets = append(targets, licence.Target{
			Dir:  filepath.Join(root, filepath.FromSlash(dir)),
			File: path.Join(dir, workspace.GoModFile),
		})
	}

	var released []string

	for _, rel := range c.releases {
		if rel.path != "" {
			released = append(released, rel.path)
		}
	}

	return licence.Check(ctx, licence.Options{
		RepoPath:      c.opts.Workspace.RepoPath,
		ReleasedPaths: released,
		List:          c.opts.Licences,
		Jobs:          c.opts.Jobs,
	}, targets)
}

// checker is safe for concurrent use once Run has set it up.
type checker struct {
	opts Options
	// gorelease builds the runner once; nil skips the API comparison.
	gorelease func() (gorelease.Runner, error)
	// releases holds every workspace module's last release by directory, read-only once Run has looked them up.
	releases map[string]release
}

// lookUpReleases fills c.releases and returns each released module's path at its last release, by directory.
func (c *checker) lookUpReleases(ctx context.Context) (map[string]string, error) {
	modules := c.opts.Workspace.Modules
	results := parallel.Map(ctx, c.opts.Jobs, modules, c.lastRelease)

	c.releases = make(map[string]release, len(modules))
	paths := make(map[string]string, len(modules))

	var errs []error

	for i, res := range results {
		if res.Err != nil {
			errs = append(errs, fmt.Errorf("finding %s's last release: %w", modules[i].Dir, res.Err))
			continue
		}

		c.releases[modules[i].Dir] = res.Value
		paths[modules[i].Dir] = res.Value.path
	}

	return paths, errors.Join(errs...)
}

// checked is one module's check: its result and the rules it broke.
type checked struct {
	module   Module
	problems []report.Problem
}

func (c *checker) check(ctx context.Context, m workspace.Module) (checked, error) {
	result, problems, err := c.module(ctx, m)

	return checked{module: result, problems: problems}, err
}

func (c *checker) module(ctx context.Context, m workspace.Module) (Module, []report.Problem, error) {
	rel := c.releases[m.Dir]
	result := Module{
		Dir:         m.Dir,
		Version:     strings.TrimSpace(m.Version),
		LastRelease: version.Plain(rel.version),
		RenamedFrom: rel.renamedFrom(m),
	}

	baseVersion, exists, err := c.baseVersion(ctx, m)
	if err != nil {
		return Module{}, nil, err
	}

	switch {
	case exists:
		result.BaseVersion = baseVersion
	case rel.version != "":
		result.Restored, result.BaseVersion = true, version.Plain(rel.version)
	default:
		result.New = true
	}

	if !m.HasVersion {
		// workspace.Check reports the missing file.
		return result, nil, nil
	}

	v, err := version.Parse(m.Version)
	if err != nil {
		return result, []report.Problem{
			problem(m, workspace.VersionFile, fmt.Sprintf("%s: %v", m.File(workspace.VersionFile), err)),
		}, nil
	}

	// Once VERSION itself is wrong, its tag and API minimum add nothing.
	if problems := c.versionRules(m, v, result); len(problems) > 0 {
		return result, problems, nil
	}

	tag := m.Tag(v)

	taken, err := c.opts.Repo.TagExists(ctx, tag)
	if err != nil {
		return Module{}, nil, err
	}

	if taken {
		return result, []report.Problem{
			problem(m, workspace.VersionFile, fmt.Sprintf("the tag %s already exists", tag)),
		}, nil
	}

	problems, err := c.apiMinimum(ctx, m, v, rel, &result)
	if err != nil {
		return Module{}, nil, err
	}

	return result, problems, nil
}

// release is a module's last release; both fields are empty when it has none.
type release struct {
	// version is the highest tag under the module's prefix whose major matches its module path, such as v0.3.0.
	version string
	// path is the module path go.mod declared at that tag.
	path string
}

// renamedFrom returns the path m was released under when m's go.mod now declares another one, and "" otherwise.
func (r release) renamedFrom(m workspace.Module) string {
	if r.path == m.Path {
		return ""
	}

	return r.path
}

func (c *checker) lastRelease(ctx context.Context, m workspace.Module) (release, error) {
	versions, err := c.opts.Repo.Versions(ctx, m.TagPrefix())
	if err != nil {
		return release{}, err
	}

	releases := m.Releases(versions)

	if len(releases) == 0 {
		return release{}, nil
	}

	r := release{version: releases[len(releases)-1]}

	data, _, err := c.opts.Repo.FileAt(ctx, m.Tag(r.version), m.File(workspace.GoModFile))
	if err != nil {
		return release{}, err
	}

	r.path = modfile.ModulePath(data)

	return r, nil
}

// baseVersion reads m's VERSION on the base branch. It reports whether m exists there at all; the version is empty when
// the file is missing or invalid, so the bump can't be compared.
func (c *checker) baseVersion(ctx context.Context, m workspace.Module) (string, bool, error) {
	_, exists, err := c.opts.Repo.FileAt(ctx, c.opts.Base, m.File(workspace.GoModFile))

	if err != nil || !exists {
		return "", false, err
	}

	data, found, err := c.opts.Repo.FileAt(ctx, c.opts.Base, m.File(workspace.VersionFile))

	if err != nil || !found {
		return "", true, err
	}

	return strings.TrimSpace(string(data)), true, nil
}

func (c *checker) versionRules(m workspace.Module, v string, result Module) []report.Problem {
	if !m.Owns(v) {
		return []report.Problem{problem(m, workspace.VersionFile, majorMismatch(m, v))}
	}

	switch {
	case result.New:
		if first := m.FirstVersion(); v != first {
			return []report.Problem{problem(m, workspace.VersionFile, fmt.Sprintf(
				"%s is new, and a new module starts at %s, not %s", m.Dir, version.Plain(first), version.Plain(v)))}
		}

		return nil
	case result.Restored:
		if semver.Compare(v, "v"+result.BaseVersion) <= 0 {
			return []report.Problem{problem(m, workspace.VersionFile, fmt.Sprintf(
				"%s was released up to %s before it was removed, so VERSION must be newer, not %s",
				m.Dir, result.BaseVersion, version.Plain(v)))}
		}

		return nil
	}

	baseV, err := version.Parse(result.BaseVersion)
	if err != nil {
		return nil
	}

	switch semver.Compare(v, baseV) {
	case 0:
		return []report.Problem{problem(m, workspace.VersionFile,
			fmt.Sprintf("%s changed without a VERSION bump: still %s, as on %s", m.Dir, version.Plain(v), c.opts.Base))}
	case -1:
		return []report.Problem{
			problem(
				m,
				workspace.VersionFile,
				fmt.Sprintf(
					"%s VERSION %s is not newer than %s on %s",
					m.Dir,
					version.Plain(v),
					result.BaseVersion,
					c.opts.Base,
				),
			),
		}
	default:
		return nil
	}
}

// apiMinimum runs gorelease against rel, m's last release, or against nothing when m has none or was renamed since,
// since gorelease suggests no version across module paths, and requires v to be at least its suggestion. A run stopped
// by its memory limit or timeout fails m with a problem naming the bound.
func (c *checker) apiMinimum(
	ctx context.Context,
	m workspace.Module,
	v string,
	rel release,
	result *Module,
) ([]report.Problem, error) {
	if c.gorelease == nil {
		return nil, nil
	}

	released := rel.version
	base, since := gorelease.BaseNone, ""

	if released != "" && rel.renamedFrom(m) == "" {
		base, since = released, " since "+released
	}

	runner, err := c.gorelease()
	if err != nil {
		return nil, err
	}

	out, err := runner.Run(ctx, filepath.Join(c.opts.Repo.Root, filepath.FromSlash(m.Dir)), base)
	if err != nil {
		if errors.Is(err, gorelease.ErrMemoryLimit) || errors.Is(err, gorelease.ErrTimeout) {
			p := problem(m, workspace.GoModFile, fmt.Sprintf("%s's API comparison was stopped: %v", m.Dir, err))
			p.Detail = out.Output

			return []report.Problem{p}, nil
		}

		return nil, err
	}

	result.APIBase, result.APIReport = base, out.Output

	var p report.Problem

	switch {
	case out.Incompatible && released != "" && semver.Major(released) != "v0":
		p = problem(m, workspace.GoModFile, fmt.Sprintf(
			"%s has incompatible API changes%s, which need a new major module path (%s)",
			m.Dir,
			since,
			nextMajorDir(m.Dir, released),
		))
	case out.Failed:
		p = problem(m, workspace.GoModFile, fmt.Sprintf("the API comparison against %s failed", base))
		p.Detail = out.Output
	case out.Suggested == "":
		p = problem(m, workspace.GoModFile, fmt.Sprintf("the API comparison against %s suggested no version", base))
		p.Detail = out.Output
	case semver.Compare(v, out.Suggested) < 0:
		p = problem(m, workspace.VersionFile, fmt.Sprintf("%s's API changes%s need at least %s, but VERSION is %s",
			m.Dir, since, version.Plain(out.Suggested), version.Plain(v)))
	default:
		return nil, nil
	}

	return []report.Problem{p}, nil
}

func problem(m workspace.Module, file, message string) report.Problem {
	return report.Problem{File: m.File(file), Module: m.Dir, Message: message}
}

// majorMismatch explains a VERSION whose major the module path doesn't take, and where a v2 or later belongs instead.
func majorMismatch(m workspace.Module, v string) string {
	message := fmt.Sprintf("%s VERSION %s is a %s, but module path %s only takes %s versions",
		m.Dir, version.Plain(v), semver.Major(v), m.Path, m.MajorsTaken())

	if major := semver.Major(v); major != "v0" && major != "v1" {
		message += fmt.Sprintf("; %s lives in %s", major, path.Join(m.TagPrefix(), major))
	}

	return message
}

// nextMajorDir returns the directory a module moves to for the major after released: logger at v1.2.0 moves to
// logger/v2, and logger/v2 at v2.1.0 to logger/v3.
func nextMajorDir(dir, released string) string {
	major, err := strconv.Atoi(strings.TrimPrefix(semver.Major(released), "v"))
	if err != nil {
		return dir + "/vN"
	}

	prefix, _, ok := module.SplitPathVersion(dir)

	if !ok {
		prefix = dir
	}

	return fmt.Sprintf("%s/v%d", prefix, major+1)
}
