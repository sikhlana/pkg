package workspace_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/tools/release/internal/fixture"
	"go.saifmahmud.name/pkg/tools/release/internal/report"
)

func TestToolsEntryInGoWork(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("tools/release", "")

	ws := load(t, f)

	assert.Empty(t, ws.Modules)
	assert.Equal(t, []report.Problem{{
		File:    "go.work",
		Message: "go.work lists tools/release, but tools/ holds repo tooling, not library modules",
	}}, ws.Check(nil))
}

func TestModuleMissingFromGoWork(t *testing.T) {
	f := fixture.New(t)
	f.Write("cache/go.mod", "module "+fixture.ModulePrefix+"/cache\n\ngo 1.27\n")

	ws := load(t, f)

	assert.Empty(t, ws.Modules)
	assert.Equal(t, []report.Problem{{
		File:    "go.work",
		Message: "cache has a go.mod but isn't registered in go.work",
	}}, ws.Check(nil))
}

func TestStaleGoWorkEntry(t *testing.T) {
	f := fixture.New(t)
	f.Use("old")

	ws := load(t, f)

	assert.Empty(t, ws.Modules)
	assert.Equal(t, []string{"old"}, ws.Uses)
	assert.Equal(t, []report.Problem{{
		File:    "go.work",
		Message: "go.work lists old, which has no go.mod",
	}}, ws.Check(nil))
}

func TestGoVersionDrift(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("logger/go.mod", "module "+fixture.ModulePrefix+"/logger\n\ngo 1.26\n")
	f.Write("go.work", "go 1.26\n\nuse ./logger\n")

	ws := load(t, f)

	assert.Equal(t, []report.Problem{
		{File: "go.work", Message: "go.work declares go 1.26, want 1.27 from .go-version"},
		{
			File:    "logger/go.mod",
			Module:  "logger",
			Message: "logger/go.mod declares go 1.26, want 1.27 from .go-version",
		},
	}, ws.Check(nil))
}

func TestGoPatchVersionMatches(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("logger/go.mod", "module "+fixture.ModulePrefix+"/logger\n\ngo 1.27.1\n")
	f.Write("go.work", "go 1.27.0\n\nuse ./logger\n")

	assert.Empty(t, load(t, f).Check(nil), "a dependency can force a patch release onto the go line")
}

func TestModulePathMatchesDirectory(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("logger/go.mod", "module "+fixture.ModulePrefix+"/log\n\ngo 1.27\n")

	assert.Equal(t, []report.Problem{{
		File:   "logger/go.mod",
		Module: "logger",
		Message: "logger/go.mod declares module " + fixture.ModulePrefix + "/log, want " +
			fixture.ModulePrefix + "/logger",
	}}, load(t, f).Check(nil))
}

func TestMajorVersionDirectory(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "1.2.0")
	f.AddModule("logger/v2", "2.0.0")

	assert.Empty(t, load(t, f).Check(nil))
}

func TestMajorVersionInPlaceIsRejected(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "2.0.0")
	f.Write("logger/go.mod", "module "+fixture.ModulePrefix+"/logger/v2\n\ngo 1.27\n")

	problems := load(t, f).Check(nil)

	require.Len(t, problems, 1)
	assert.Equal(t, "logger/go.mod declares module "+fixture.ModulePrefix+"/logger/v2, want "+
		fixture.ModulePrefix+"/logger", problems[0].Message)
}

func TestInvalidModulePath(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger/v1", "1.0.0")

	problems := load(t, f).Check(nil)

	require.Len(t, problems, 1)
	assert.Equal(t, "logger/v1/go.mod", problems[0].File)
	assert.Contains(t, problems[0].Message, "logger/v1/go.mod declares an invalid module path")
}

func TestMissingReadmeAndVersion(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "")
	f.Remove("logger/README.md")

	ws := load(t, f)

	assert.Equal(t, []report.Problem{
		{File: "logger/README.md", Module: "logger", Message: "logger has no README.md"},
		{File: "logger/VERSION", Module: "logger", Message: "logger has no VERSION file"},
	}, ws.Check(nil))
}

func TestMissingMakefile(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Remove("logger/Makefile")

	ws := load(t, f)

	assert.Equal(t, []report.Problem{
		{File: "logger/Makefile", Module: "logger", Message: "logger has no Makefile"},
	}, ws.Check(nil))
}

func TestMakefileWithoutTheModuleInclude(t *testing.T) {
	for name, content := range map[string]string{
		"own targets":       "test:\n\tgo test ./...\n",
		"optional include":  "-include $(REPO_ROOT)/make/module.mk\n",
		"commented out":     "# include $(REPO_ROOT)/make/module.mk\n",
		"relative path":     "include ../make/module.mk\n",
		"bare path":         "include make/module.mk\n",
		"in a recipe":       "all:\n\tinclude $(REPO_ROOT)/make/module.mk\n",
		"indented":          "  include $(REPO_ROOT)/make/module.mk\n",
		"in a define block": "define INCLUDE\ninclude $(REPO_ROOT)/make/module.mk\nendef\n",
	} {
		t.Run(name, func(t *testing.T) {
			f := fixture.New(t)
			f.AddModule("logger", "0.1.0")
			f.Write("logger/Makefile", content)

			ws := load(t, f)

			assert.Equal(t, []report.Problem{{
				File:   "logger/Makefile",
				Module: "logger",
				Message: "logger/Makefile doesn't include make/module.mk: it needs the line " +
					"include $(REPO_ROOT)/make/module.mk",
			}}, ws.Check(nil))
		})
	}
}

func TestNestedModuleWithARelativeInclude(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("http/server", "0.1.0")
	f.Write("http/server/Makefile", "include ../make/module.mk\n")

	problems := load(t, f).Check(nil)

	require.Len(t, problems, 1)
	assert.Equal(t, "http/server/Makefile", problems[0].File)
}

func TestMakefileWithTheModuleIncludeAndMore(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("logger/Makefile", fixture.Makefile+"\nextra:\n\ttrue\n")

	assert.Empty(t, load(t, f).Check(nil))
}

// oldPrefix is the repository path fixture modules were released under before a rename.
const oldPrefix = "github.com/release-fixture/old"

func TestModulePathAfterARename(t *testing.T) {
	released := map[string]string{"logger": oldPrefix + "/logger"}

	tests := []struct {
		name     string
		dir      string
		path     string
		problems []report.Problem
	}{
		{name: "not yet renamed", dir: "logger", path: oldPrefix + "/logger"},
		{name: "renamed to its directory", dir: "logger", path: fixture.ModulePrefix + "/logger"},
		{
			name: "renamed to anything else",
			dir:  "logger",
			path: "example.com/log",
			problems: []report.Problem{{
				File:    "logger/go.mod",
				Module:  "logger",
				Message: "logger/go.mod declares module example.com/log, want " + fixture.ModulePrefix + "/logger",
			}},
		},
		{
			name: "new module under an old path",
			dir:  "cache",
			path: oldPrefix + "/cache",
			problems: []report.Problem{
				{
					File:    "cache/go.mod",
					Module:  "cache",
					Message: "cache/go.mod declares module " + oldPrefix + "/cache, want " + fixture.ModulePrefix + "/cache",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := fixture.New(t)
			f.AddModule(tt.dir, "0.1.0")
			f.Write(tt.dir+"/go.mod", "module "+tt.path+"\n\ngo "+fixture.GoVersion+"\n")

			assert.Equal(t, tt.problems, load(t, f).Check(released))
		})
	}
}
