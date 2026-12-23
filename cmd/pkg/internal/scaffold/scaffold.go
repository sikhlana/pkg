// Package scaffold writes create-go-project scaffolds from the templates embedded in pkg: an HTTP service or a
// command-line tool, as its own repository or as a unit in a monorepo. It checks every input before writing anything,
// writes only the paths its manifest names inside the target directory, never replaces a file that's there, and
// reports what it wrote, what it skipped and what's left to do.
package scaffold

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/module"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/baked"
)

//go:embed templates
var templates embed.FS

// Variant is the kind of program a scaffold is.
type Variant string

// The variants pkg new offers.
const (
	HTTPService Variant = "http-service"
	CLITool     Variant = "cli-tool"
)

// Layout is where a scaffold lives.
type Layout string

// The layouts pkg new offers.
const (
	// Standalone is a scaffold that is its own repository.
	Standalone Layout = "standalone"
	// Unit is a scaffold inside a monorepo, whose root holds the repository-wide files.
	Unit Layout = "unit"
)

// Variants returns the variants pkg new offers.
func Variants() []Variant {
	return []Variant{HTTPService, CLITool}
}

// Layouts returns the layouts pkg new offers.
func Layouts() []Layout {
	return []Layout{Standalone, Unit}
}

// UnitsDir is where a unit goes under the repository root, unless its directory is given.
const UnitsDir = "services"

// namePattern is the rule a project's name follows: a leading lowercase letter, so its environment variables are
// names a shell can export, and a trailing letter or digit, so it's an image name docker accepts.
var namePattern = regexp.MustCompile(`^[a-z]([a-z0-9-]*[a-z0-9])?$`)

// majorVersion matches a module path element that is only a major version suffix, which go build skips when it names a
// binary.
var majorVersion = regexp.MustCompile(`^v[0-9]+$`)

// Options are pkg new's inputs, as given.
type Options struct {
	// Type is the variant.
	Type string
	// Layout is the layout.
	Layout string
	// Name is the project's name: lowercase letters, digits and -, starting with a letter and ending with a letter or
	// digit.
	Name string
	// Module is the Go module path.
	Module string
	// Dir is the target directory; empty is the current directory for a standalone scaffold, and services/<name> under
	// the repository root for a unit.
	Dir string
	// Description, when given, replaces the templates' TODO description text.
	Description string
}

// Plan is a scaffold ready to write: its inputs checked, its place resolved.
type Plan struct {
	Variant     Variant
	Layout      Layout
	Name        string
	Module      string
	Description string
	// Env is the environment prefix: the name uppercased, with - as _.
	Env string
	// Binary is what go build . names the binary: the module path's last element less a major version suffix.
	Binary string
	// Dir is the target directory, absolute.
	Dir string
	// Root is the repository root, for a unit.
	Root string
	// UnitDir is a unit's path from Root, slash-separated.
	UnitDir string
}

// Result is what Write did.
type Result struct {
	// Written and Skipped are the paths written and the ones left as they were because they existed, slash-separated
	// and relative to the target directory, in the manifest's order.
	Written []string
	Skipped []string
}

// NewPlan checks o and resolves where the scaffold goes, relative to the working directory cwd, without writing
// anything. A unit's repository root comes from git, run in cwd.
func NewPlan(ctx context.Context, o Options, cwd string) (Plan, error) {
	p := Plan{
		Variant:     Variant(o.Type),
		Layout:      Layout(o.Layout),
		Name:        o.Name,
		Module:      o.Module,
		Description: strings.Join(strings.Fields(o.Description), " "),
	}

	if err := p.check(); err != nil {
		return Plan{}, err
	}

	p.Env = strings.ReplaceAll(strings.ToUpper(p.Name), "-", "_")
	p.Binary = binaryName(p.Module)

	if p.Layout == Standalone {
		dir, err := resolve(cwd, o.Dir)
		if err != nil {
			return Plan{}, err
		}

		p.Dir = dir

		return p, nil
	}

	root, err := repoRoot(ctx, cwd)
	if err != nil {
		return Plan{}, err
	}

	p.Root = root
	p.Dir = filepath.Join(root, UnitsDir, p.Name)

	if o.Dir != "" {
		if p.Dir, err = resolve(cwd, o.Dir); err != nil {
			return Plan{}, err
		}
	}

	rel, err := filepath.Rel(root, p.Dir)

	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return Plan{}, fmt.Errorf("%w: %s isn't below %s", ErrOutsideRepository, p.Dir, root)
	}

	p.UnitDir = filepath.ToSlash(rel)

	return p, nil
}

// check reports the first invalid input, naming it.
func (p Plan) check() error {
	switch {
	case !slices.Contains(Variants(), p.Variant):
		return fmt.Errorf("%w %q: pkg new offers %s and %s", ErrUnknownType, p.Variant, HTTPService, CLITool)
	case !slices.Contains(Layouts(), p.Layout):
		return fmt.Errorf("%w %q: pkg new offers %s and %s", ErrUnknownLayout, p.Layout, Standalone, Unit)
	case !namePattern.MatchString(p.Name):
		return fmt.Errorf("%w %q: start with a lowercase letter, end with a lowercase letter or digit, and use only "+
			"lowercase letters, digits and - between", ErrInvalidName, p.Name)
	}

	if err := module.CheckPath(p.Module); err != nil {
		return fmt.Errorf("%w %q: %w", ErrInvalidModule, p.Module, err)
	}

	return nil
}

// RootRel returns the relative path from a unit's directory back to the repository root, such as ../.., or empty for a
// standalone scaffold.
func (p Plan) RootRel() string {
	if p.UnitDir == "" {
		return ""
	}

	return strings.TrimSuffix(strings.Repeat("../", strings.Count(p.UnitDir, "/")+1), "/")
}

// Write writes every file of the plan's variant and layout into its directory, creating the directory when it's
// missing. A path that exists is left as it is and reported as skipped; every other file is still written.
func (p Plan) Write() (Result, error) {
	if err := os.MkdirAll(p.Dir, 0o755); err != nil { //nolint:gosec // A project directory is world-readable.
		return Result{}, fmt.Errorf("creating %s: %w", p.Dir, err)
	}

	fill := p.replacer()

	var r Result

	for _, e := range manifest() {
		if !e.Includes(p.Variant, p.Layout) {
			continue
		}

		written, err := p.writeEntry(e, fill)
		if err != nil {
			return r, err
		}

		if written {
			r.Written = append(r.Written, e.Output)
		} else {
			r.Skipped = append(r.Skipped, e.Output)
		}
	}

	return r, nil
}

// writeEntry writes one manifest entry, reporting false when its path already exists.
func (p Plan) writeEntry(e entry, fill *strings.Replacer) (bool, error) {
	target := filepath.Join(p.Dir, filepath.FromSlash(e.Output))

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // Project directories are public.
		return false, fmt.Errorf("creating %s: %w", filepath.Dir(target), err)
	}

	if e.Template == "" {
		err := os.Symlink(e.Link, target)

		switch {
		case errors.Is(err, fs.ErrExist):
			return false, nil
		case err != nil:
			return false, fmt.Errorf("linking %s: %w", target, err)
		default:
			return true, nil
		}
	}

	data, err := templates.ReadFile(path.Join("templates", e.Template))
	if err != nil {
		return false, fmt.Errorf("reading template %s: %w", e.Template, err)
	}

	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // Project files are public.

	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("creating %s: %w", target, err)
	}

	if _, err = f.WriteString(fill.Replace(string(data))); err != nil {
		_ = f.Close()

		return false, fmt.Errorf("writing %s: %w", target, err)
	}

	if err = f.Close(); err != nil {
		return false, fmt.Errorf("writing %s: %w", target, err)
	}

	return true, nil
}

// replacer fills the templates' placeholders, and their TODO description text when a description was given.
func (p Plan) replacer() *strings.Replacer {
	pairs := []string{
		"{{NAME}}", p.Name,
		"{{MODULE}}", p.Module,
		"{{ENV}}", p.Env,
		"{{GO_VERSION}}", baked.GoVersion,
		"{{BINARY}}", p.Binary,
		"{{GOLANGCI_LINT_VERSION}}", strings.TrimPrefix(baked.GolangciLintVersion, "v"),
		"{{MODERNIZE_VERSION}}", baked.ModernizeVersion,
		"{{UNIT_DIR}}", p.UnitDir,
		"{{ROOT_REL}}", p.RootRel(),
	}

	if p.Description != "" {
		// Prose ends in a full stop; a command's short description, a Go string, doesn't.
		short := strings.TrimSuffix(p.Description, ".")
		sentence := short + "."

		pairs = append(pairs,
			"TODO: what {{NAME}} is, in one or two sentences.", sentence,
			"TODO: what {{NAME}} does, in one or two sentences.", sentence,
			`"TODO: one-line description"`, strconv.Quote(short),
			"TODO: one-line description.", sentence,
		)
	}

	return strings.NewReplacer(pairs...)
}

// binaryName returns the name go build . gives a main package at modulePath's root: its last element, or the one
// before it when the last is a major version suffix.
func binaryName(modulePath string) string {
	dir, last := path.Split(modulePath)

	if majorVersion.MatchString(last) && dir != "" {
		return path.Base(dir)
	}

	return last
}

// resolve returns dir, relative to cwd unless it's absolute, with symbolic links in its existing part resolved, so it
// compares with the repository root git reports.
func resolve(cwd, dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(cwd, dir)
	}

	missing := ""

	for existing := filepath.Clean(dir); ; existing = filepath.Dir(existing) {
		resolved, err := filepath.EvalSymlinks(existing)
		if err == nil {
			return filepath.Join(resolved, missing), nil
		}

		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("resolving %s: %w", dir, err)
		}

		missing = filepath.Join(filepath.Base(existing), missing)
	}
}

// repoRoot returns the root of the git repository holding dir, or ErrNoRepository.
func repoRoot(ctx context.Context, dir string) (string, error) {
	var stderr strings.Builder

	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--show-toplevel")
	cmd.Dir = dir
	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%w: running git rev-parse in %s: %w: %s", ErrNoRepository, dir, err,
			strings.TrimSpace(stderr.String()))
	}

	return resolve(dir, strings.TrimSpace(string(out)))
}
