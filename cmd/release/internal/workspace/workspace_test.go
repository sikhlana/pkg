package workspace_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cmd/release/internal/fixture"
	"go.saifmahmud.name/pkg/cmd/release/internal/report"
	"go.saifmahmud.name/pkg/cmd/release/internal/workspace"
)

func TestLoad(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.3.0")
	f.AddModule("http/server", "")

	ws := load(t, f)

	assert.Equal(t, fixture.ModulePrefix, ws.RepoPath)
	assert.Equal(t, fixture.GoVersion, ws.GoVersion)
	assert.Equal(t, fixture.GoVersion, ws.WorkGoVersion)
	require.Len(t, ws.Modules, 2)

	assert.Equal(t, workspace.Module{
		Dir:              "http/server",
		Path:             fixture.ModulePrefix + "/http/server",
		GoVersion:        fixture.GoVersion,
		HasReadme:        true,
		HasMakefile:      true,
		IncludesModuleMk: true,
	}, ws.Modules[0])
	assert.Equal(t, workspace.Module{
		Dir:              "logger",
		Path:             fixture.ModulePrefix + "/logger",
		GoVersion:        fixture.GoVersion,
		Version:          "0.3.0\n",
		HasVersion:       true,
		HasReadme:        true,
		HasMakefile:      true,
		IncludesModuleMk: true,
	}, ws.Modules[1])
}

func TestToolingIsNotALibraryModule(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("tools/gen/go.mod", "module "+fixture.ModulePrefix+"/tools/gen\n\ngo 1.27\n")

	ws := load(t, f)

	assert.Equal(t, []string{"logger"}, dirs(ws.Modules))
	assert.Equal(t, []string{"logger"}, ws.GoModDirs)
	assert.Empty(t, ws.Check(nil))
}

func TestFindGoModDirsSkipsIgnoredDirectories(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("logger/testdata/mod/go.mod", "module example.com/fixture\n")
	f.Write("_scratch/go.mod", "module example.com/scratch\n")
	f.Write(".hidden/go.mod", "module example.com/hidden\n")

	ws := load(t, f)

	assert.Equal(t, []string{"logger"}, ws.GoModDirs)
	assert.Empty(t, ws.Check(nil))
}

func TestOwnerAndNested(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("http", "0.1.0")
	f.AddModule("http/server", "0.1.0")
	f.AddModule("httpx", "0.1.0")

	ws := load(t, f)

	dirs := ws.Dirs()

	owner, ok := workspace.OwnerDir(dirs, "http/server/server.go")
	require.True(t, ok)
	assert.Equal(t, "http/server", owner)

	owner, ok = workspace.OwnerDir(dirs, "http/client.go")
	require.True(t, ok)
	assert.Equal(t, "http", owner)

	owner, ok = workspace.OwnerDir(dirs, "httpx/x.go")
	require.True(t, ok)
	assert.Equal(t, "httpx", owner)

	_, ok = workspace.OwnerDir(dirs, "README.md")
	assert.False(t, ok)

	_, ok = workspace.OwnerDir(dirs, "http")
	assert.False(t, ok)

	assert.Equal(t, []string{"http/server"}, ws.Nested(ws.Modules[0]))
	assert.Empty(t, ws.Nested(ws.Modules[1]))
}

func TestParseUses(t *testing.T) {
	uses, err := workspace.ParseUses([]byte("go 1.27\n\nuse (\n\t./metrics\n\t./tools/gen\n\t./http/server\n)\n"))
	require.NoError(t, err)
	assert.Equal(t, []string{"http/server", "metrics"}, uses)

	_, err = workspace.ParseUses([]byte("use (\n"))
	require.ErrorContains(t, err, "parsing go.work")
}

func TestLoadErrors(t *testing.T) {
	f := fixture.New(t)
	f.Remove("go.work")

	_, err := workspace.Load(f.Root)
	require.ErrorContains(t, err, "reading go.work")

	f.Write("go.work", "go 1.27\n")
	f.Remove(".go-version")

	_, err = workspace.Load(f.Root)
	require.ErrorContains(t, err, "reading .go-version")

	f.Write(".go-version", "1.27\n")
	f.Remove(".module-path")

	_, err = workspace.Load(f.Root)
	require.ErrorIs(t, err, workspace.ErrModulePath)
	require.ErrorContains(t, err, ".module-path: no such file or directory")
}

// The declared path names the modules, wherever the repository is hosted: nothing here mentions example.com/libs but
// .module-path and the go.mod files.
func TestModulesAreNamedUnderTheDeclaredPath(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("logger/go.mod", "module example.com/libs/logger\n\ngo 1.27\n")
	f.Write(".module-path", "example.com/libs\n")

	ws := load(t, f)

	assert.Equal(t, "example.com/libs", ws.RepoPath)
	assert.Empty(t, ws.Check(nil))

	f.Write("logger/go.mod", "module example.com/other/logger\n\ngo 1.27\n")

	assert.Equal(t, []report.Problem{{
		File:    "logger/go.mod",
		Module:  "logger",
		Message: "logger/go.mod declares module example.com/other/logger, want example.com/libs/logger",
	}}, load(t, f).Check(nil))
}

func TestModulePathFileIsTrimmed(t *testing.T) {
	f := fixture.New(t)

	for name, content := range map[string]string{
		"no final newline":    "example.com/libs",
		"blank lines around":  "\n example.com/libs \n\n",
		"Windows line ending": "example.com/libs\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			f.Write(".module-path", content)

			assert.Equal(t, "example.com/libs", load(t, f).RepoPath)
		})
	}
}

func TestModulePathFileWithoutAModulePath(t *testing.T) {
	f := fixture.New(t)

	for name, tc := range map[string]struct {
		content string
		holds   string
	}{
		"empty":     {content: "", holds: `""`},
		"blank":     {content: "\n", holds: `""`},
		"a URL":     {content: "https://example.com/libs\n", holds: `"https://example.com/libs"`},
		"no domain": {content: "libs\n", holds: `"libs"`},
		"two lines": {content: "example.com/libs\nexample.com/more\n", holds: `"example.com/libs\nexample.com/more"`},
	} {
		t.Run(name, func(t *testing.T) {
			f.Write(".module-path", tc.content)

			_, err := workspace.Load(f.Root)
			require.ErrorIs(t, err, workspace.ErrModulePath)
			require.ErrorContains(t, err, ".module-path")
			require.ErrorContains(t, err, tc.holds)
		})
	}
}
