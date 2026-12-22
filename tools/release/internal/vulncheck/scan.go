package vulncheck

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"go.saifmahmud.name/pkg/tools/release/internal/parallel"
	"go.saifmahmud.name/pkg/tools/release/internal/workspace"
)

// RunFunc runs govulncheck over target, a module's directory or a binary's path, and returns its -format json output.
// An error means the scan didn't complete.
type RunFunc func(ctx context.Context, target string) ([]byte, error)

// ToolPrefix starts a scanned binary's Result.Dir (tool:buf), keeping tools apart from the module directories in the
// report and the issue's marker.
const ToolPrefix = "tool:"

// Binary is a tool's executable to scan, such as one mise.toml pins.
type Binary struct {
	// Name names the tool in the report, such as buf.
	Name string
	// Path is the executable.
	Path string
}

// Govulncheck runs a govulncheck binary.
type Govulncheck struct {
	path string
}

// NewGovulncheck finds the govulncheck executable named by path, a name looked up on PATH or a path relative to the
// working directory or absolute, and resolves it to an absolute path once, since every scan runs in another directory.
func NewGovulncheck(path string) (Govulncheck, error) {
	bin, err := exec.LookPath(path)
	if err != nil {
		return Govulncheck{}, fmt.Errorf("finding govulncheck: %w", err)
	}

	if bin, err = filepath.Abs(bin); err != nil {
		return Govulncheck{}, fmt.Errorf("resolving govulncheck: %w", err)
	}

	return Govulncheck{path: bin}, nil
}

// Run scans the module in dir, with GOWORK=off so sibling modules resolve as a consumer sees them. govulncheck exits
// zero in JSON mode whatever it finds, so a non-zero exit is an error carrying its standard error.
func (g Govulncheck) Run(ctx context.Context, dir string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, g.path, "-format", "json", "./...") //nolint:gosec // Resolved by NewGovulncheck.
	cmd.Dir = dir

	// cmd.Environ, not os.Environ, so PWD matches Dir.
	cmd.Env = append(cmd.Environ(), "GOWORK=off")

	return run(cmd, "in "+dir)
}

// RunBinary scans the Go executable at path for the vulnerable symbols it links. Without the source, govulncheck can't
// tell whether a linked symbol is reachable, so every one it reports counts.
func (g Govulncheck) RunBinary(ctx context.Context, path string) ([]byte, error) {
	//nolint:gosec // Resolved by NewGovulncheck; path is a binary the caller chose to scan.
	cmd := exec.CommandContext(ctx, g.path, "-mode=binary", "-format", "json", path)

	return run(cmd, "on "+path)
}

func run(cmd *exec.Cmd, target string) ([]byte, error) {
	var stdout, stderr bytes.Buffer

	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("running govulncheck %s: %w: %s", target, err, strings.TrimSpace(stderr.String()))
	}

	return stdout.Bytes(), nil
}

// Dirs returns the directories to scan, slash-separated and relative to the root: every library module in ws, then
// every tool workspace.ToolDirs finds.
func Dirs(ws workspace.Workspace) ([]string, error) {
	tools, err := workspace.ToolDirs(ws.Root)
	if err != nil {
		return nil, err
	}

	return append(ws.Dirs(), tools...), nil
}

// Scan runs run in each of dirs, relative to root, up to jobs at once, and returns a Result per directory in the same
// order. Jobs below 1 mean 1. A directory whose scan fails doesn't stop the others: Scan returns the results of the
// ones that completed together with an error joining every failure, so a caller can still report them, marked
// incomplete. A caller must not treat a partial scan as complete: it would read as fixed advisories.
func Scan(ctx context.Context, root string, dirs []string, jobs int, run RunFunc) ([]Result, error) {
	return scan(ctx, dirs, jobs, func(ctx context.Context, i int) ([]byte, error) {
		return run(ctx, filepath.Join(root, filepath.FromSlash(dirs[i])))
	})
}

// ScanBinaries runs run on each binary's path, up to jobs at once, and returns a Result per binary, named ToolPrefix
// and its Name (tool:buf), in the same order. Failures are handled as Scan handles them.
func ScanBinaries(ctx context.Context, binaries []Binary, jobs int, run RunFunc) ([]Result, error) {
	names := make([]string, 0, len(binaries))

	for _, b := range binaries {
		names = append(names, ToolPrefix+b.Name)
	}

	return scan(ctx, names, jobs, func(ctx context.Context, i int) ([]byte, error) {
		return run(ctx, binaries[i].Path)
	})
}

// scan runs one scan per name, the ith calling run with i, and returns a Result per completed scan named after it.
func scan(
	ctx context.Context,
	names []string,
	jobs int,
	run func(context.Context, int) ([]byte, error),
) ([]Result, error) {
	indices := make([]int, len(names))

	for i := range indices {
		indices[i] = i
	}

	scans := parallel.Map(ctx, jobs, indices, func(ctx context.Context, i int) ([]Advisory, error) {
		out, err := run(ctx, i)
		if err != nil {
			return nil, err
		}

		return Parse(bytes.NewReader(out))
	})

	results := make([]Result, 0, len(names))

	var errs []error

	for i, s := range scans {
		// A scan that never ran, or panicked, fails like any other: it has no findings to report, but isn't clean
		// either.
		if s.Err != nil {
			errs = append(errs, fmt.Errorf("scanning %s: %w", names[i], s.Err))
			continue
		}

		results = append(results, Result{Dir: names[i], Advisories: s.Value})
	}

	if len(errs) > 0 {
		return results, fmt.Errorf("%w: %w", ErrIncomplete, errors.Join(errs...))
	}

	return results, nil
}
