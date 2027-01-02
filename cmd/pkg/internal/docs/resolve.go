// Package docs finds a module's README at the version the current project resolves it, through the go command and its
// module cache, and prints its sections: the Usage section, one topic under it, or another section, read through
// internal/readme, so whatever pkg readme lint accepts, docs can print.
package docs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/baked"
	"go.saifmahmud.name/pkg/cmd/pkg/internal/readme"
)

// latest is the version query for a module's newest release.
const latest = "latest"

// Lookup returns the module of index that name names: its package name or its module path. An unknown name fails with
// ErrUnknownModule.
func Lookup(index []baked.Module, name string) (baked.Module, error) {
	for _, m := range index {
		if m.Package == name || m.Path == name {
			return m, nil
		}
	}

	return baked.Module{}, fmt.Errorf("%w %q: pkg docs alone lists them", ErrUnknownModule, name)
}

// Source is where a module's README was read from.
type Source struct {
	// Dir is the module's directory: in the module cache, or a local directory a workspace or replacement names.
	Dir string
	// Version is the version read, or empty for a local directory.
	Version string
}

// Resolve finds modulePath as the project in dir resolves it, a workspace counting as a project: the local directory a
// workspace or replacement names, the version the project requires, or, outside a project or in one that doesn't use
// the module, the newest release. A failure the go command reports in resolving it inside a project fails Resolve
// rather than falling back to the newest release. Downloads run outside the project, so they never touch its go.sum.
func Resolve(ctx context.Context, dir, modulePath string) (Source, error) {
	inside, err := insideProject(ctx, dir)
	if err != nil {
		return Source{}, err
	}

	if !inside {
		return download(ctx, modulePath, latest)
	}

	m, err := listModule(ctx, dir, modulePath)
	if err != nil {
		return Source{}, err
	}

	switch {
	case m.Error != nil && strings.Contains(m.Error.Err, "not a known dependency"):
		return download(ctx, modulePath, latest)
	case m.Error != nil:
		return Source{}, fmt.Errorf("%w: %s", ErrResolve, m.Error.Err)
	case m.Dir != "":
		return Source{Dir: m.Dir, Version: m.Version}, nil
	default:
		return download(ctx, modulePath, m.Version)
	}
}

// ReadReadme returns the README in a module's directory.
func (s Source) ReadReadme() ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(s.Dir, readme.File))
	if err != nil {
		return nil, fmt.Errorf("reading the README: %w", err)
	}

	return data, nil
}

// goModule is the part of go list's JSON for a module that Resolve reads.
type goModule struct {
	Path    string `json:"Path"`
	Version string `json:"Version"`
	Dir     string `json:"Dir"`
	Error   *struct {
		Err string `json:"Err"`
	} `json:"Error"`
}

// downloadedModule is the part of go mod download's JSON for a module that Resolve reads. Its Error is the text itself,
// not an object as go list's is.
type downloadedModule struct {
	Version string `json:"Version"`
	Dir     string `json:"Dir"`
	Error   string `json:"Error"`
}

// insideProject reports whether dir is inside a module or a workspace, as the go command sees it.
func insideProject(ctx context.Context, dir string) (bool, error) {
	out, err := runGo(ctx, dir, nil, "env", "-json", "GOMOD", "GOWORK")
	if err != nil {
		return false, err
	}

	var env struct {
		GOMOD  string `json:"GOMOD"`
		GOWORK string `json:"GOWORK"`
	}

	if err = json.Unmarshal(out, &env); err != nil {
		return false, fmt.Errorf("reading go env's output: %w", err)
	}

	inModule := env.GOMOD != "" && env.GOMOD != os.DevNull
	inWorkspace := env.GOWORK != "" && env.GOWORK != "off"

	return inModule || inWorkspace, nil
}

// listModule asks the go command in dir how the project resolves modulePath. A module the build doesn't use comes back
// with its error, not as a failure. It reads go.mod whatever the project or GOFLAGS says: a vendor directory knows
// neither an unused module nor a replacement's directory, and -mod=mod would let the go command write go.sum.
func listModule(ctx context.Context, dir, modulePath string) (goModule, error) {
	out, err := runGo(ctx, dir, nil, "list", "-mod=readonly", "-m", "-e", "-json", modulePath)
	if err != nil {
		return goModule{}, err
	}

	var m goModule

	if err = json.Unmarshal(out, &m); err != nil {
		return goModule{}, fmt.Errorf("reading go list's output: %w", err)
	}

	return m, nil
}

// download fetches modulePath at version into the module cache, from a temporary directory outside any module or
// workspace, and returns where it is.
func download(ctx context.Context, modulePath, version string) (Source, error) {
	tmp, err := os.MkdirTemp("", "pkg-docs-")
	if err != nil {
		return Source{}, fmt.Errorf("creating a directory to download from: %w", err)
	}

	defer func() { _ = os.RemoveAll(tmp) }()

	out, err := runGo(ctx, tmp, []string{"GOWORK=off"}, "mod", "download", "-json", modulePath+"@"+version)

	var m downloadedModule

	// The reason a download failed is only in the output: with -json, standard error stays empty.
	if jsonErr := json.Unmarshal(out, &m); jsonErr == nil && m.Error != "" {
		return Source{}, fmt.Errorf("%w: %s", ErrResolve, m.Error)
	}

	if err != nil {
		return Source{}, err
	}

	if m.Dir == "" {
		return Source{}, fmt.Errorf("%w: go mod download reported no directory for %s@%s", ErrResolve, modulePath,
			version)
	}

	return Source{Dir: m.Dir, Version: m.Version}, nil
}

// runGo runs the go command in dir with extra environment variables, returning its standard output. A failure carries
// its standard error.
func runGo(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer

	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir

	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return stdout.Bytes(), fmt.Errorf("running go %s: %w: %s", strings.Join(args, " "), err,
			strings.TrimSpace(stderr.String()))
	}

	return stdout.Bytes(), nil
}
