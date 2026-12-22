package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cli"
	"go.saifmahmud.name/pkg/cmd/pkg/internal/readme"
)

// libraryReadme is a library README that follows the outline.
const libraryReadme = "# lib/libx\n\nlibx does one thing.\n\n## Configuration\n\nNone.\n\n## Exported Members\n\n" +
	"| Name | Description |\n|------|-------------|\n| New | Returns a Thing. |\n\n## Usage\n\n### Standalone\n\n" +
	"Call New.\n\n### With fx\n\nList the Module.\n"

func TestReadmeLintPasses(t *testing.T) {
	root := newRepo(t)
	dir := writeModule(t, root, "lib/libx", libraryReadme)
	tool := writeModule(t, root, "tools/release", "Anything.\n")

	out, err := run(t, "readme", "lint", dir, tool)
	require.NoError(t, err)
	assert.Empty(t, out)
}

func TestReadmeLintReports(t *testing.T) {
	root := newRepo(t)
	good := writeModule(t, root, "lib/good", strings.ReplaceAll(libraryReadme, "libx", "good"))
	bad := writeModule(t, root, "lib/libx", strings.Replace(libraryReadme, "### With fx\n\nList the Module.\n", "", 1))
	writeFile(t, root, "docs/auth.md", "# Auth\n")

	t.Chdir(root)

	out, err := run(t, "readme", "lint", good, bad, "docs")

	exit, ok := errors.AsType[*cli.ExitError](err)
	require.True(t, ok, "the error is an ExitError: %v", err)
	assert.Equal(t, 1, exit.Code)
	require.ErrorIs(t, err, errReadmeProblems)

	assert.Equal(t,
		filepath.Join(bad, "README.md")+":15:1: ## Usage has no ### With fx subsection\n"+
			filepath.Join(root, "docs", "README.md")+":1:1: directory holds no module: docs has no go.mod\n",
		out)
}

func TestReadmeLintMissingReadme(t *testing.T) {
	dir := writeModule(t, newRepo(t), "lib/libx", "")

	out, err := run(t, "readme", "lint", dir)
	require.ErrorIs(t, err, errReadmeProblems)
	assert.Equal(t, filepath.Join(dir, "README.md")+":1:1: lib/libx has no README.md\n", out)
}

// run runs pkg with args and returns what it printed on standard output.
func run(t *testing.T, args ...string) (string, error) {
	t.Helper()

	var out bytes.Buffer

	root := newRoot()
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(args)

	err := root.ExecuteContext(t.Context())

	return out.String(), err
}

// newRepo returns the root of a repository fixture: a directory holding a go.work. Symbolic links in the path are
// resolved, so paths built from it match what the command derives from the working directory.
func newRepo(t *testing.T) string {
	t.Helper()

	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	writeFile(t, root, "go.work", "go 1.27\n")

	return root
}

// writeModule writes a module at rel under root, with readme as its README unless it's empty, and returns its
// directory.
func writeModule(t *testing.T, root, rel, readme string) string {
	t.Helper()

	writeFile(t, root, filepath.Join(rel, "go.mod"), "module example.com/"+filepath.ToSlash(rel)+"\n\ngo 1.27\n")

	if readme != "" {
		writeFile(t, root, filepath.Join(rel, "README.md"), readme)
	}

	return filepath.Join(root, rel)
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()

	path := filepath.Join(root, rel)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func TestReadmeNew(t *testing.T) {
	root := newRepo(t)
	library := writeModule(t, root, "lib/libx", "")
	double := writeModule(t, root, "lib/liby", "")
	writeModule(t, root, "testing/libytest", "")
	command := writeModule(t, root, "cmd/foo", "")

	tests := []struct {
		dir  string
		want []string
	}{
		{dir: library, want: []string{"# lib/libx\n", "## Usage\n\n### Standalone\n"}},
		{dir: double, want: []string{"# lib/liby\n", "## Test Helpers\n"}},
		{dir: command, want: []string{"# cmd/foo\n", "go run example.com/cmd/foo@latest --help\n", "## Commands\n"}},
	}

	for _, tt := range tests {
		t.Run(filepath.Base(tt.dir), func(t *testing.T) {
			out, err := run(t, "readme", "new", tt.dir)
			require.NoError(t, err)
			assert.Equal(t, "wrote "+filepath.Join(tt.dir, "README.md")+"\n", out)

			written, err := os.ReadFile(filepath.Join(tt.dir, "README.md"))
			require.NoError(t, err)

			for _, w := range tt.want {
				assert.Contains(t, string(written), w)
			}

			if filepath.Base(tt.dir) == "libx" {
				assert.NotContains(t, string(written), "## Test Helpers")
			}

			out, err = run(t, "readme", "lint", tt.dir)
			require.NoError(t, err)
			assert.Empty(t, out, "the lint accepts the skeleton as written")
		})
	}
}

func TestReadmeNewRefusesExisting(t *testing.T) {
	dir := writeModule(t, newRepo(t), "lib/libx", "# Mine\n")

	_, err := run(t, "readme", "new", dir)
	require.ErrorIs(t, err, readme.ErrExists)

	kept, err := os.ReadFile(filepath.Join(dir, "README.md"))
	require.NoError(t, err)
	assert.Equal(t, "# Mine\n", string(kept))
}

func TestReadmeNewRefusesTools(t *testing.T) {
	dir := writeModule(t, newRepo(t), "tools/release", "")

	_, err := run(t, "readme", "new", dir)
	require.ErrorIs(t, err, readme.ErrNoOutline)
	assert.NoFileExists(t, filepath.Join(dir, "README.md"))
}
