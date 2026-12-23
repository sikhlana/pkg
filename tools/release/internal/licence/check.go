package licence

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"go.saifmahmud.name/pkg/tools/release/internal/parallel"
	"go.saifmahmud.name/pkg/tools/release/internal/report"
)

// Target is a module whose dependencies [Check] classifies.
type Target struct {
	// Dir is the module's directory.
	Dir string
	// File is the module's go.mod, slash-separated and relative to the repository root, which problems are reported
	// against.
	File string
	// Module is the library module's directory, or empty for repository tooling.
	Module string
}

// Options configures [Check].
type Options struct {
	// RepoPath is the repository's module path prefix. Its modules are skipped: the repository's root LICENSE covers
	// them.
	RepoPath string
	// ReleasedPaths are the module paths the repository's modules were last released under. A module mid-move to
	// [Options.RepoPath] may still declare, or require a sibling under, its released path; those modules are skipped
	// too.
	ReleasedPaths []string
	// List lists a target's dependencies.
	List Lister
	// Jobs is how many targets [Check] lists at once. Zero means 1.
	Jobs int
}

// Check lists each target's dependencies, up to [Options.Jobs] at once, and reports every one whose licence isn't accepted
// or can't be recognised against the target's go.mod, skipping the repository's own modules. A target whose
// dependencies can't be listed, or whose licence files can't be read, is a problem too, and the other targets are still
// checked. An error means a target's check never finished, as when ctx ends first.
func Check(ctx context.Context, opts Options, targets []Target) ([]report.Problem, error) {
	results := parallel.Map(ctx, opts.Jobs, targets, opts.check)

	var (
		problems []report.Problem
		errs     []error
	)

	for i, res := range results {
		if res.Err != nil {
			errs = append(errs, fmt.Errorf("checking %s's licences: %w", targets[i].name(), res.Err))
			continue
		}

		problems = append(problems, res.Value...)
	}

	return problems, errors.Join(errs...)
}

// check classifies t's dependencies. A listing that fails because ctx ended is ctx's error, not a problem: the go
// command it killed failed for no reason of the module's.
func (o Options) check(ctx context.Context, t Target) ([]report.Problem, error) {
	deps, err := o.List(ctx, t.Dir)

	switch {
	case err != nil && ctx.Err() != nil:
		return nil, context.Cause(ctx)
	case err != nil:
		return []report.Problem{t.problem(fmt.Sprintf("listing %s's dependencies failed", t.name()), err.Error())}, nil
	}

	var problems []report.Problem

	for _, d := range deps {
		if o.ours(d.Path) {
			continue
		}

		if p, ok := t.classify(d); !ok {
			problems = append(problems, p)
		}
	}

	return problems, nil
}

// ours reports whether modPath is one of the repository's modules: under RepoPath, or a released path.
func (o Options) ours(modPath string) bool {
	return modPath == o.RepoPath || strings.HasPrefix(modPath, o.RepoPath+"/") ||
		slices.Contains(o.ReleasedPaths, modPath)
}

// classify reports the problem with d's licence, if any, against t.
func (t Target) classify(d Dependency) (report.Problem, bool) {
	v, err := Classify(d.Dir)
	if err != nil {
		return t.problem(
			fmt.Sprintf("classifying the licence of %s %s, which %s builds, failed", d.Path, d.Version, t.name()),
			err.Error(),
		), false
	}

	switch v.Kind {
	case NotAccepted:
		return t.problem(fmt.Sprintf("%s builds %s %s, licensed %s, which isn't an accepted licence",
			t.name(), d.Path, d.Version, strings.Join(v.Licences, ", ")), ""), false
	case Unrecognised:
		if len(v.Unrecognised) == 0 {
			return t.problem(fmt.Sprintf("%s builds %s %s, which has no licence file, so its licence isn't recognised",
				t.name(), d.Path, d.Version), ""), false
		}

		return t.problem(fmt.Sprintf("%s builds %s %s, whose licence file %s isn't recognised",
			t.name(), d.Path, d.Version, strings.Join(v.Unrecognised, ", ")), ""), false
	case Accepted:
	}

	return report.Problem{}, true
}

// name is how messages refer to the target: its go.mod's directory.
func (t Target) name() string {
	return path.Dir(t.File)
}

func (t Target) problem(message, detail string) report.Problem {
	return report.Problem{File: t.File, Module: t.Module, Message: message, Detail: detail}
}
