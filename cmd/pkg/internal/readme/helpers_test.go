package readme_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// conforming is a library README that follows the outline, for tests to break one way at a time.
const conforming = "# lib/libx\n" +
	"\n" +
	"libx does one thing.\n" +
	"\n" +
	"## Configuration\n" +
	"\n" +
	"| Field | Type | Description |\n" +
	"|-------|------|-------------|\n" +
	"| port | int | The port. |\n" +
	"\n" +
	"## Exported Members\n" +
	"\n" +
	"| Name | Description |\n" +
	"|------|-------------|\n" +
	"| New | Returns a Thing. |\n" +
	"\n" +
	"## Usage\n" +
	"\n" +
	"### Standalone\n" +
	"\n" +
	"```bash\n" +
	"# not a heading\n" +
	"go get example.com/lib/libx\n" +
	"```\n" +
	"\n" +
	"### With fx\n" +
	"\n" +
	"List the Module.\n"

// newRepo returns the root of a repository fixture: a directory holding a go.work.
func newRepo(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	writeFile(t, root, "go.work", "go 1.27\n")

	return root
}

// newModule writes a module at rel under root, with readme as its README unless it's empty, and returns its
// directory.
func newModule(t *testing.T, root, rel, readme string) string {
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
