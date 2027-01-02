// Package publish creates the GitHub release, and with it the tag, for every library module version that has none yet,
// and, in a public repository, announces each new version to the Go module proxy.
package publish

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/mod/semver"

	"go.saifmahmud.name/pkg/cmd/release/internal/git"
	"go.saifmahmud.name/pkg/cmd/release/internal/parallel"
	"go.saifmahmud.name/pkg/cmd/release/internal/version"
	"go.saifmahmud.name/pkg/cmd/release/internal/workspace"
)

// Options configures Run.
type Options struct {
	// Repo is the repository, checked out at SHA with every tag fetched.
	Repo git.Repo
	// Workspace is the workspace at SHA, read from a clean working tree.
	Workspace workspace.Workspace
	// SHA is the checked-out commit new tags point at.
	SHA string
	// Releases looks up and creates releases, and says whether the repository is public.
	Releases Releases
	// Proxy announces a public repository's new versions.
	Proxy Announcer
	// Jobs is how many modules Run prepares, and how many versions it announces, at once. Zero means 1. Releases are
	// created one at a time whatever it is.
	Jobs int
}

// Run creates a release, tagged as workspace.Module.Tag names it, for every library module whose VERSION has no release
// yet, and leaves the others untouched, so it's safe to re-run. A new tag points at opts.SHA; an existing tag without a
// release keeps its commit. One module failing doesn't stop the others; the returned error joins every failure.
//
// Every GitHub request runs one at a time, in module order, as GitHub asks: first the lookups for an existing release,
// then the creates, then, when any release was created, one lookup of the repository's visibility. Only the work that
// doesn't touch GitHub runs up to opts.Jobs at once: the pending versions' release notes, read from git, and, once
// every release is created, the module proxy announcements. An announcement that failed, or never ran because ctx
// ended after the visibility was read, is only a warning in its Outcome.ProxyErr. When ctx ends before then, with a
// release created, the lookup fails, and [Report.VisibilityErr] stands for every version's missing announcement.
//
// An announcement names the module to a public service for good, so Run makes none unless GitHub says the repository is
// public. [Report.NotPublic] and [Report.VisibilityErr] say when it made none, and neither fails the run.
func Run(ctx context.Context, opts Options) (Report, error) {
	jobs := opts.Jobs
	modules := opts.Workspace.Modules
	outcomes := make([]Outcome, len(modules))
	versions := make([]string, len(modules))

	var pending []int

	for i, m := range modules {
		var unreleased bool

		outcomes[i], versions[i], unreleased = opts.lookUp(ctx, m)

		if unreleased {
			pending = append(pending, i)
		}
	}

	built := parallel.Map(ctx, jobs, pending, func(ctx context.Context, i int) (prepared, error) {
		release, skipped, err := opts.newRelease(ctx, modules[i], versions[i])

		return prepared{release: release, skipped: skipped}, err
	})

	var created []int

	for j, i := range pending {
		if outcomes[i].Err = built[j].Err; outcomes[i].Err != nil {
			continue
		}

		if outcomes[i].Err = opts.Releases.Create(ctx, built[j].Value.release); outcomes[i].Err != nil {
			continue
		}

		outcomes[i].Status = StatusCreated
		outcomes[i].Skipped = built[j].Value.skipped
		created = append(created, i)
	}

	r := Report{Outcomes: outcomes}

	if len(created) > 0 {
		switch public, err := opts.Releases.Public(ctx); {
		case err != nil:
			r.VisibilityErr = err
		case !public:
			r.NotPublic = true
		default:
			opts.announce(ctx, created, versions, outcomes)
		}
	}

	var errs []error

	for _, o := range outcomes {
		if o.Err != nil {
			errs = append(errs, fmt.Errorf("publishing %s: %w", o.Dir, o.Err))
		}
	}

	// An interrupted run fails, even where the interruption only left announcements, which are warnings, undone.
	if ctx.Err() != nil {
		errs = append(errs, fmt.Errorf("publishing interrupted: %w", context.Cause(ctx)))
	}

	return r, errors.Join(errs...)
}

// announce announces the versions of the modules at the indexes in created, up to o.Jobs at once, and records each
// failure in the module's outcome.
func (o Options) announce(ctx context.Context, created []int, versions []string, outcomes []Outcome) {
	modules := o.Workspace.Modules

	announced := parallel.Map(ctx, o.Jobs, created, func(ctx context.Context, i int) (struct{}, error) {
		return struct{}{}, o.Proxy.Announce(ctx, modules[i].Path, versions[i])
	})

	for k, i := range created {
		outcomes[i].ProxyErr = announced[k].Err

		// Announce names the version in its own errors; one Map made doesn't.
		if fromMap(announced[k].Err) {
			outcomes[i].ProxyErr = fmt.Errorf("announcing %s@%s: %w", modules[i].Path, versions[i], announced[k].Err)
		}
	}
}

// fromMap reports whether err is one parallel.Map made for an item, because its function never ran, panicked or never
// returned, rather than the function's own.
func fromMap(err error) bool {
	return errors.Is(err, parallel.ErrNotRun) || errors.Is(err, parallel.ErrPanic) ||
		errors.Is(err, parallel.ErrNoResult)
}

// prepared is a pending version's release, and the versions skipped since the module's previous release.
type prepared struct {
	release Release
	skipped []string
}

// lookUp reads m's version and asks GitHub whether it has a release. It returns m's outcome so far, failed or released,
// the version, and whether it still needs a release.
func (o Options) lookUp(ctx context.Context, m workspace.Module) (Outcome, string, bool) {
	outcome := Outcome{Dir: m.Dir, Status: StatusFailed}

	v, err := version.Parse(m.Version)
	if err != nil {
		outcome.Err = fmt.Errorf("reading %s: %w", m.File(workspace.VersionFile), err)
		return outcome, "", false
	}

	if !m.Owns(v) {
		outcome.Err = fmt.Errorf("%w: %s is %s, but %s takes only %s versions",
			ErrPathMajor, m.File(workspace.VersionFile), version.Plain(v), m.Path, m.MajorsTaken())

		return outcome, "", false
	}

	outcome.Tag = m.Tag(v)

	released, err := o.Releases.Exists(ctx, outcome.Tag)

	switch {
	case err != nil:
		outcome.Err = err
		return outcome, v, false
	case released:
		outcome.Status = StatusReleased
		return outcome, v, false
	}

	return outcome, v, true
}

// newRelease builds m's release for v, and lists the versions skipped since m's previous release.
func (o Options) newRelease(ctx context.Context, m workspace.Module, v string) (Release, []string, error) {
	tag := m.Tag(v)

	tagged, err := o.Repo.TagExists(ctx, tag)
	if err != nil {
		return Release{}, nil, err
	}

	release := Release{Tag: tag, Target: o.SHA}
	end := o.SHA

	if tagged {
		release.Target, end = "", tag
	}

	versions, err := o.Repo.Versions(ctx, m.TagPrefix())
	if err != nil {
		return Release{}, nil, err
	}

	from, previous := "", version.Below(m.Releases(versions), v)

	if previous != "" {
		from = m.Tag(previous)
	}

	if release.Notes, err = o.notes(ctx, m, from, end); err != nil {
		return Release{}, nil, err
	}

	skipped, err := o.skippedVersions(ctx, m, v, previous, from, end)
	if err != nil {
		return Release{}, nil, err
	}

	return release, skipped, nil
}

// skippedVersions returns, in ascending order, the versions m's VERSION held in commits from from to end that sit
// between previous (exclusive) and v and have no tag.
func (o Options) skippedVersions(
	ctx context.Context,
	m workspace.Module,
	v, previous, from, end string,
) ([]string, error) {
	file := m.File(workspace.VersionFile)

	commits, err := o.Repo.Commits(ctx, from, end, file)
	if err != nil {
		return nil, err
	}

	var skipped []string

	for _, commit := range commits {
		var (
			held   string
			tagged bool
		)

		if held, err = heldVersion(ctx, o.Repo, commit, file); err != nil {
			return nil, err
		}

		if held == "" || !m.Owns(held) || slices.Contains(skipped, held) ||
			semver.Compare(held, v) >= 0 || (previous != "" && semver.Compare(held, previous) <= 0) {
			continue
		}

		if tagged, err = o.Repo.TagExists(ctx, m.Tag(held)); err != nil {
			return nil, err
		}

		if !tagged {
			skipped = append(skipped, held)
		}
	}

	semver.Sort(skipped)

	return skipped, nil
}

// heldVersion returns the version file held at commit, or "" when it was missing or invalid there.
func heldVersion(ctx context.Context, repo git.Repo, commit, file string) (string, error) {
	data, found, err := repo.FileAt(ctx, commit, file)

	if err != nil || !found {
		return "", err
	}

	held, err := version.Parse(string(data))
	if err != nil {
		return "", nil //nolint:nilerr // An invalid VERSION in history was never released either.
	}

	return held, nil
}

// notes lists the subjects of the commits from from to end that touch m's files, excluding nested modules; every such
// commit when from is empty, for a first release.
func (o Options) notes(ctx context.Context, m workspace.Module, from, end string) (string, error) {
	pathspecs := []string{m.Dir}

	for _, nested := range o.Workspace.Nested(m) {
		pathspecs = append(pathspecs, ":(exclude)"+nested)
	}

	subjects, err := o.Repo.Subjects(ctx, from, end, pathspecs...)
	if err != nil {
		return "", err
	}

	var b strings.Builder

	for _, subject := range subjects {
		fmt.Fprintf(&b, "- %s\n", subject)
	}

	return b.String(), nil
}
