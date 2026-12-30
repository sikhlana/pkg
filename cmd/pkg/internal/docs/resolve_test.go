package docs_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/baked"
	"go.saifmahmud.name/pkg/cmd/pkg/internal/docs"
)

func TestLookup(t *testing.T) {
	index := []baked.Module{
		{Path: "go.saifmahmud.name/pkg/cli", Package: "cli"},
		{Path: healthPath, Package: "httphealth"},
	}

	for _, name := range []string{"httphealth", healthPath} {
		m, err := docs.Lookup(index, name)
		require.NoError(t, err)
		assert.Equal(t, healthPath, m.Path)
	}

	_, err := docs.Lookup(index, "httphealthz")
	require.ErrorIs(t, err, docs.ErrUnknownModule)
	assert.ErrorContains(t, err, `no module of this repository is named "httphealthz": pkg docs alone lists them`)
}

func TestResolveInsideProject(t *testing.T) {
	goEnv(t)

	dir := project(t, "v0.4.0", true)

	got := resolve(t, dir)
	assert.Equal(t, "v0.4.0", got.Version)
	assert.Contains(t, readUsage(t, got), "Usage of v0.4.0.")
}

func TestResolveInsideProjectNotDownloaded(t *testing.T) {
	goEnv(t)

	dir := project(t, "v0.4.0", true)

	// A fresh module cache: the project still pins v0.4.0, which Resolve downloads.
	t.Setenv("GOMODCACHE", t.TempDir())

	got := resolve(t, dir)
	assert.Equal(t, "v0.4.0", got.Version)
	assert.Contains(t, readUsage(t, got), "Usage of v0.4.0.")
}

func TestResolveLeavesGoSumUnchanged(t *testing.T) {
	goEnv(t)

	dir := project(t, "v0.4.0", true)
	t.Setenv("GOMODCACHE", t.TempDir())

	before, err := os.ReadFile(filepath.Join(dir, "go.sum"))
	require.NoError(t, err)

	resolve(t, dir)

	after, err := os.ReadFile(filepath.Join(dir, "go.sum"))
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after))
}

func TestResolveInsideWorkspace(t *testing.T) {
	goEnv(t)

	root := t.TempDir()
	local := filepath.Join(root, "httphealth")
	app := filepath.Join(root, "app")

	writeFile(t, local, "go.mod", "module "+healthPath+"\n\ngo 1.27\n")
	writeFile(t, local, "README.md", usageOf("the local directory"))
	writeFile(t, app, "go.mod", "module example.com/app\n\ngo 1.27\n")
	writeFile(t, root, "go.work", "go 1.27\n\nuse (\n\t./app\n\t./httphealth\n)\n")

	for _, dir := range []string{app, root} {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			got := resolve(t, dir)

			resolved, err := filepath.EvalSymlinks(got.Dir)
			require.NoError(t, err)

			want, err := filepath.EvalSymlinks(local)
			require.NoError(t, err)

			assert.Equal(t, want, resolved)
			assert.Contains(t, readUsage(t, got), "Usage of the local directory.")
		})
	}
}

func TestResolveOutsideProject(t *testing.T) {
	goEnv(t)

	got := resolve(t, t.TempDir())
	assert.Equal(t, "v0.5.0", got.Version)
	assert.Contains(t, readUsage(t, got), "Usage of v0.5.0.")
}

func TestResolveProjectWithoutTheModule(t *testing.T) {
	goEnv(t)

	got := resolve(t, project(t, "", false))
	assert.Equal(t, "v0.5.0", got.Version)
}

// TestResolveProjectTheGoCommandRejects checks a failure the go command reports inside a project fails Resolve, with
// the go command's error, rather than falling back to the newest release.
func TestResolveProjectTheGoCommandRejects(t *testing.T) {
	goEnv(t)

	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/app\n\ngo 1.99\n\nrequire "+healthPath+" v0.4.0\n")

	_, err := docs.Resolve(t.Context(), dir, healthPath)
	require.Error(t, err)
	assert.ErrorContains(t, err, "go.mod requires go >= 1.99")
}

// TestResolveSaysWhyADownloadFailed checks the reason go mod download gives reaches the caller. With -json it's in the
// output, as a string, and standard error is empty.
func TestResolveSaysWhyADownloadFailed(t *testing.T) {
	goEnv(t)
	t.Setenv("GOPROXY", "off")

	_, err := docs.Resolve(t.Context(), t.TempDir(), healthPath)
	require.ErrorIs(t, err, docs.ErrResolve)
	assert.ErrorContains(t, err, "module lookup disabled by GOPROXY=off")
}

func TestResolveInsideVendoredProject(t *testing.T) {
	for name, c := range map[string]struct {
		imports string
		version string
		usage   string
	}{
		"module not used":                {imports: "example.com/other", version: "v0.5.0", usage: "Usage of v0.5.0."},
		"module replaced by a directory": {imports: healthPath, usage: "Usage of the local directory."},
	} {
		t.Run(name, func(t *testing.T) {
			goEnv(t)

			got := resolve(t, vendored(t, c.imports))

			if c.version != "" {
				assert.Equal(t, c.version, got.Version)
			}

			assert.Contains(t, readUsage(t, got), c.usage)
		})
	}
}

// TestResolveNeverWritesGoSum checks a GOFLAGS that lets the go command update go.mod and go.sum doesn't let Resolve
// change the project.
func TestResolveNeverWritesGoSum(t *testing.T) {
	goEnv(t)
	t.Setenv("GOFLAGS", "-modcacherw -mod=mod")

	dir := project(t, "v0.4.0", false)

	assert.Equal(t, "v0.4.0", resolve(t, dir).Version)
	assert.NoFileExists(t, filepath.Join(dir, "go.sum"))
}

// vendored writes a project importing path, which it replaces with a local directory, and vendors it.
func vendored(t *testing.T, path string) string {
	t.Helper()

	root := t.TempDir()
	app, local := filepath.Join(root, "app"), filepath.Join(root, "local")

	writeFile(t, local, "go.mod", "module "+path+"\n\ngo 1.27\n")
	writeFile(t, local, "local.go", "// Package local is testdata.\npackage local\n")
	writeFile(t, local, "README.md", usageOf("the local directory"))
	writeFile(t, app, "go.mod",
		"module example.com/app\n\ngo 1.27\n\nrequire "+path+" v0.4.0\n\nreplace "+path+" => ../local\n")
	writeFile(t, app, "main.go", "package main\n\nimport _ \""+path+"\"\n\nfunc main() {}\n")

	goCmd(t, app, "mod", "vendor")

	return app
}

func resolve(t *testing.T, dir string) docs.Source {
	t.Helper()

	got, err := docs.Resolve(t.Context(), dir, healthPath)
	require.NoError(t, err)

	return got
}

func readUsage(t *testing.T, s docs.Source) string {
	t.Helper()

	data, err := docs.ReadReadme(s)
	require.NoError(t, err)

	return string(data)
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()

	require.NoError(t, os.MkdirAll(dir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
}
