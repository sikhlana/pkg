package docs_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/mod/module"
	"golang.org/x/mod/zip"
)

// healthPath is the testdata module's path, a real module path so the index can name it.
const healthPath = "go.saifmahmud.name/pkg/http/httphealth"

// usageOf returns a README whose Usage section names version, so a test can tell which version was read.
func usageOf(version string) string {
	return "# http/httphealth\n\nProbes.\n\n## Configuration\n\nNone.\n\n## Exported Members\n\n" +
		"| Name | Description |\n|------|-------------|\n| Module | The module. |\n\n" +
		"## Usage\n\n### Standalone\n\nUsage of " + version + ".\n\n### With fx\n\nList the Module.\n"
}

// goEnv points the go command at a file-based proxy holding v0.4.0 and v0.5.0 of the testdata module, with a
// temporary module cache and no checksum database.
func goEnv(t *testing.T) {
	t.Helper()

	proxy := t.TempDir()

	for _, version := range []string{"v0.4.0", "v0.5.0"} {
		publish(t, proxy, healthPath, version, map[string]string{
			"go.mod":    "module " + healthPath + "\n\ngo 1.27\n",
			"health.go": "// Package httphealth is testdata.\npackage httphealth\n",
			"README.md": usageOf(version),
		})
	}

	t.Setenv("GOPROXY", "file://"+filepath.ToSlash(proxy))
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("GOFLAGS", "-modcacherw")
	t.Setenv("GOPRIVATE", "")
	t.Setenv("GONOPROXY", "")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOWORK", "")
}

// publish writes version of a module holding files into a file-based proxy.
func publish(t *testing.T, proxy, path, version string, files map[string]string) {
	t.Helper()

	src := t.TempDir()

	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(src, name), []byte(content), 0o600))
	}

	escaped, err := module.EscapePath(path)
	require.NoError(t, err)

	dir := filepath.Join(proxy, filepath.FromSlash(escaped), "@v")
	require.NoError(t, os.MkdirAll(dir, 0o750))

	f, err := os.Create(filepath.Join(dir, version+".zip"))
	require.NoError(t, err)
	require.NoError(t, zip.CreateFromDir(f, module.Version{Path: path, Version: version}, src))
	require.NoError(t, f.Close())

	require.NoError(t, os.WriteFile(filepath.Join(dir, version+".mod"), []byte(files["go.mod"]), 0o600))

	info, err := json.Marshal(map[string]any{"Version": version, "Time": time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, version+".info"), info, 0o600))

	list, err := os.OpenFile(filepath.Join(dir, "list"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	require.NoError(t, err)

	_, err = list.WriteString(version + "\n")
	require.NoError(t, err)
	require.NoError(t, list.Close())
}

// project writes a module requiring the testdata module at version, unless version is empty, and returns its
// directory. With sums, its go.sum holds the requirement's checksums, which the go command writes.
func project(t *testing.T, version string, sums bool) string {
	t.Helper()

	dir := t.TempDir()
	mod := "module example.com/app\n\ngo 1.27\n"

	if version != "" {
		mod += "\nrequire " + healthPath + " " + version + "\n"
	}

	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o600))

	if sums {
		goCmd(t, dir, "mod", "download", healthPath)
	}

	return dir
}

func goCmd(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "go", args...)
	cmd.Dir = dir

	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "go %s: %s", strings.Join(args, " "), out)
}
