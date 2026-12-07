// Package mise reads the tool pins in mise.toml and resolves the binaries mise installs for them.
package mise

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"fmt"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/mod/module"
)

// File pins every tool a developer or CI runs.
const File = "mise.toml"

// goBackend prefixes a tool built from source with the Go from .go-version.
const goBackend = "go:"

// Pins parses mise.toml's [tools] table, keyed by tool. Empty data, a missing file, has no pins.
func Pins(data []byte) (map[string]any, error) {
	var file struct {
		Tools map[string]any `toml:"tools"`
	}

	if err := toml.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", File, err)
	}

	return file.Tools, nil
}

// IsGoBackend reports whether the tool keyed key builds from source with the Go from .go-version.
func IsGoBackend(key string) bool {
	return strings.HasPrefix(key, goBackend)
}

// BinaryName returns the name of the binary a tool's key installs: the last path element after the backend, less a
// major version suffix (go:go.uber.org/mock/mockgen is mockgen, go:github.com/goreleaser/goreleaser/v2 is goreleaser),
// or the key itself when it has no backend (buf).
func BinaryName(key string) string {
	_, tool, ok := strings.Cut(key, ":")

	if !ok {
		return key
	}

	if prefix, _, split := module.SplitPathVersion(tool); split {
		tool = prefix
	}

	return path.Base(tool)
}

// Binary is a pinned tool's installed executable.
type Binary struct {
	// Name is the binary's name, as BinaryName returns it.
	Name string
	// Path is where mise installed it.
	Path string
}

// WhichFunc returns the path of the executable mise runs for name.
type WhichFunc func(ctx context.Context, name string) (string, error)

// GoBinaries returns, sorted by name, the installed binary of every tool pins holds that was built by Go, so
// govulncheck can scan it; any other, such as shellcheck, is left out. A tool which can't resolve is an error, so a
// tool that isn't installed is never silently left unscanned.
func GoBinaries(ctx context.Context, pins map[string]any, which WhichFunc) ([]Binary, error) {
	var binaries []Binary

	for key := range pins {
		name := BinaryName(key)

		p, err := which(ctx, name)
		if err != nil {
			return nil, err
		}

		goBuilt, err := isGoExecutable(p)
		if err != nil {
			return nil, fmt.Errorf("reading %s's binary: %w", name, err)
		}

		if goBuilt {
			binaries = append(binaries, Binary{Name: name, Path: p})
		}
	}

	slices.SortFunc(binaries, func(a, b Binary) int { return strings.Compare(a.Name, b.Name) })

	return binaries, nil
}

// isGoExecutable reports whether the executable at p was built by Go. A file that can't be opened or parsed is an
// error, not a no.
func isGoExecutable(p string) (bool, error) {
	f, err := os.Open(p)
	if err != nil {
		return false, err
	}

	defer func() { _ = f.Close() }()

	_, err = buildinfo.Read(f)

	switch {
	case err == nil:
		return true, nil
	// buildinfo's error for an executable without Go's build info. Its value is unexported but pinned by go:linkname,
	// which packages outside the standard library rely on, so its text is stable. Any other failure, such as a
	// truncated file buildinfo can't parse, is an error.
	case err.Error() == "not a Go executable":
		return false, nil
	default:
		return false, err
	}
}

// Which returns a WhichFunc running mise which in dir, where mise reads dir's mise.toml.
func Which(dir string) WhichFunc {
	return func(ctx context.Context, name string) (string, error) {
		var stdout, stderr bytes.Buffer

		cmd := exec.CommandContext(ctx, "mise", "which", name)
		cmd.Dir = dir
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr

		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("finding %s with mise which: %w: %s", name, err, strings.TrimSpace(stderr.String()))
		}

		return strings.TrimSpace(stdout.String()), nil
	}
}
