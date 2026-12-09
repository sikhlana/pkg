package licence

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// Dependency is a module whose packages a module builds.
type Dependency struct {
	// Path is the module path.
	Path string
	// Version is the module's version.
	Version string
	// Dir is the module's directory in the module cache.
	Dir string
}

// Lister returns the dependencies the module in dir builds. An error means they couldn't all be listed.
type Lister func(ctx context.Context, dir string) ([]Dependency, error)

// pkg is the part of go list's output [GoList] reads.
type pkg struct {
	ImportPath string      `json:"ImportPath"`
	Standard   bool        `json:"Standard"`
	Module     *pkgModule  `json:"Module"`
	Error      *pkgError   `json:"Error"`
	DepsErrors []*pkgError `json:"DepsErrors"`
}

type pkgModule struct {
	Main    bool   `json:"Main"`
	Path    string `json:"Path"`
	Version string `json:"Version"`
	Dir     string `json:"Dir"`
}

type pkgError struct {
	Err string `json:"Err"`
}

// DefaultTimeout bounds a module's whole listing, all six go list runs, matching gorelease's per-module limit, so a
// stalled module download fails the module rather than holding the job until its own timeout kills the whole report.
const DefaultTimeout = 10 * time.Minute

// GoList lists dependencies with the go command. The zero GoList runs "go" from PATH with [DefaultTimeout].
type GoList struct {
	// Go is the go command, by default "go" looked up on PATH.
	Go string
	// Timeout bounds a module's whole listing, all its go list runs together. Zero means [DefaultTimeout].
	Timeout time.Duration
}

// build is one configuration go list runs under.
type build struct {
	goos string
	cgo  bool
}

func (b build) String() string {
	if b.cgo {
		return b.goos + " with cgo"
	}

	return b.goos + " without cgo"
}

// List is a [Lister]. It runs go list -e -deps -mod=readonly over the module's packages with GOWORK=off, once for each
// of GOOS linux, darwin and windows with cgo on and with it off, since a consumer may build natively on any of them,
// where cgo is on by default, or build a static binary without it, and returns the union of the modules of every
// package outside the standard library, sorted by path. Test imports aren't listed. Since go list -e reports most load
// failures on the packages, a listing fails when the go command exits non-zero or when any package outside the standard
// library has an error, a dependency error or no module; the error wraps [ErrListing] and lists each such failure once,
// with the builds it occurred in, except that a package build constraints exclude in a configuration is left out of
// that build. The main module's own packages aren't listed. A listing past [GoList.Timeout] fails with an error
// wrapping [ErrTimeout].
func (g GoList) List(ctx context.Context, dir string) ([]Dependency, error) {
	timeout := cmp.Or(g.Timeout, DefaultTimeout)

	listCtx, cancel := context.WithTimeoutCause(ctx, timeout, ErrTimeout)
	defer cancel()

	l := listing{seen: map[Dependency]bool{}, failures: map[string][]string{}}

	for _, goos := range []string{"linux", "darwin", "windows"} {
		for _, cgo := range []bool{true, false} {
			b := build{goos: goos, cgo: cgo}

			pkgs, err := g.run(listCtx, dir, b)

			switch {
			case err != nil && ctx.Err() == nil && errors.Is(context.Cause(listCtx), ErrTimeout):
				return nil, fmt.Errorf("%w: running go list for %s: listing took over %s", ErrTimeout, b, timeout)
			case err != nil:
				return nil, err
			}

			l.add(pkgs, b)
		}
	}

	if len(l.failures) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrListing, describeFailures(l.failures))
	}

	deps := make([]Dependency, 0, len(l.seen))

	for d := range l.seen {
		deps = append(deps, d)
	}

	slices.SortFunc(deps, func(a, b Dependency) int { return strings.Compare(a.Path, b.Path) })

	return deps, nil
}

// listing gathers the builds' results.
type listing struct {
	// seen holds every dependency listed.
	seen map[Dependency]bool
	// failures maps each distinct failure to the builds it occurred in: one dependency error reaches every package
	// importing it, in every build.
	failures map[string][]string
}

// add records the modules and failures of the packages outside the standard library that one build listed.
// A package excluded by build constraints, and the copy of that error its importers carry, isn't built in that
// configuration, so it's left out of that build rather than failing the listing; the main module's own packages aren't
// dependencies.
func (l listing) add(pkgs []pkg, b build) {
	for _, p := range pkgs {
		if p.Standard || (p.Error != nil && excluded(p.Error.Err)) {
			continue
		}

		for _, f := range packageFailures(p) {
			l.failures[f] = append(l.failures[f], b.String())
		}

		if p.Module != nil && p.Module.Dir != "" && !p.Module.Main {
			l.seen[Dependency{Path: p.Module.Path, Version: p.Module.Version, Dir: p.Module.Dir}] = true
		}
	}
}

// excluded reports whether err, a go list package error, is the go command's error for a package build constraints
// exclude entirely in this configuration, as a package whose every file imports "C" is without cgo.
func excluded(err string) bool {
	return strings.HasPrefix(err, "build constraints exclude all Go files in ")
}

func (g GoList) run(ctx context.Context, dir string, b build) ([]pkg, error) {
	var stdout, stderr bytes.Buffer

	cgo := "CGO_ENABLED=0"

	if b.cgo {
		cgo = "CGO_ENABLED=1"
	}

	// -mod=readonly on the command line wins over a GOFLAGS=-mod=mod, which would fetch a missing go.sum entry and
	// pass instead of failing the listing.
	args := []string{
		"list",
		"-e",
		"-deps",
		"-mod=readonly",
		"-json=ImportPath,Standard,Module,Error,DepsErrors",
		"./...",
	}
	goCmd := cmp.Or(g.Go, "go")
	cmd := exec.CommandContext(ctx, goCmd, args...)
	cmd.Dir = dir
	// CGO_ENABLED is always set: the go command turns cgo off for a GOOS that isn't the host's. go list without
	// -compiled needs no C compiler.
	cmd.Env = append(cmd.Environ(), "GOWORK=off", "GOOS="+b.goos, cgo)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// go list may start children of its own; don't wait on their pipes after it's killed.
	cmd.WaitDelay = 10 * time.Second

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf(
			"%w: running go list for %s: %w: %s",
			ErrListing,
			b,
			err,
			strings.TrimSpace(stderr.String()),
		)
	}

	var pkgs []pkg

	for dec := json.NewDecoder(&stdout); ; {
		var p pkg

		err := dec.Decode(&p)

		if errors.Is(err, io.EOF) {
			return pkgs, nil
		}

		if err != nil {
			return nil, fmt.Errorf("reading go list's output for %s: %w", b, err)
		}

		pkgs = append(pkgs, p)
	}
}

// packageFailures describes what's wrong with a package outside the standard library: its own error, its dependency
// errors, or its lack of a module. Errors are keyed on their text alone, so the copy every importer carries merges.
func packageFailures(p pkg) []string {
	var failures []string

	if p.Error != nil {
		failures = append(failures, p.Error.Err)
	}

	for _, e := range p.DepsErrors {
		if !excluded(e.Err) {
			failures = append(failures, e.Err)
		}
	}

	if p.Module == nil || p.Module.Dir == "" {
		failures = append(failures, p.ImportPath+": no module")
	}

	return failures
}

// describeFailures lists each failure once, sorted, followed by the builds it occurred in.
func describeFailures(failures map[string][]string) string {
	lines := make([]string, 0, len(failures))

	for f, builds := range failures {
		slices.Sort(builds)
		lines = append(lines, fmt.Sprintf("%s (%s)", f, strings.Join(slices.Compact(builds), ", ")))
	}

	slices.Sort(lines)

	return strings.Join(lines, "\n")
}
