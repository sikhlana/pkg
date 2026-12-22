package licence_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/mod/module"
	modzip "golang.org/x/mod/zip"

	"go.saifmahmud.name/pkg/tools/release/internal/licence"
	"go.saifmahmud.name/pkg/tools/release/internal/report"
)

const fixtureRepoPath = "example.com/repo"

// The fixture library module builds plain (MIT) and a sibling of the repository with no licence file on every
// platform, cgodep (GPL-3.0, only files importing "C") on every platform with cgo, winonly (GPL-3.0) only on Windows, cgoonly (GPL-3.0) only on macOS with cgo, as a default macOS build has
// it, nocgo (GPL-3.0) only without cgo, as a static container build has it, and imports testonly (GPL-3.0) only from
// its tests.
func TestGoListClassifiesWhatConsumersBuild(t *testing.T) {
	lib := fixtureLibrary(t)
	// An environment with cgo off, as the go command's default for a GOOS that isn't the host's: the lister sets
	// CGO_ENABLED itself for each listing.
	t.Setenv("CGO_ENABLED", "0")

	problems, err := licence.Check(t.Context(), licence.Options{RepoPath: fixtureRepoPath, List: licence.GoList{}.List},
		[]licence.Target{{Dir: lib, File: "lib/go.mod", Module: "lib"}})
	require.NoError(t, err)

	assert.Equal(t, fixtureProblems(), problems)
}

// Mid-move to a new repository path: the module still declares the path it was last released under, which go list
// reports as the main module, and requires a sibling under that sibling's released path. Neither is classified.
func TestGoListSkipsTheMainModuleAndReleasedPaths(t *testing.T) {
	lib := fixtureLibrary(t)

	problems, err := licence.Check(t.Context(), licence.Options{
		RepoPath:      "example.com/newrepo",
		ReleasedPaths: []string{fixtureRepoPath + "/sibling"},
		List:          licence.GoList{}.List,
	}, []licence.Target{{Dir: lib, File: "lib/go.mod", Module: "lib"}})
	require.NoError(t, err)

	assert.Equal(t, fixtureProblems(), problems)
}

// fixtureProblems are the problems the fixture library has: every GPL-3.0 dependency a consumer builds, cgodep from the
// builds with cgo, where it isn't excluded.
func fixtureProblems() []report.Problem {
	var problems []report.Problem

	for _, dep := range []string{"cgodep", "cgoonly", "nocgo", "winonly"} {
		problems = append(problems, report.Problem{
			File:    "lib/go.mod",
			Module:  "lib",
			Message: "lib builds example.com/" + dep + " v1.0.0, licensed GPL-3.0, which isn't an accepted licence",
		})
	}

	return problems
}

func TestGoListFailsOnAMissingGoSumEntry(t *testing.T) {
	for name, goflags := range map[string]string{
		"default": "",
		// -mod=mod in GOFLAGS would fetch the missing entry and pass; the lister's -mod=readonly wins over it.
		"GOFLAGS=-mod=mod": "-mod=mod",
	} {
		t.Run(name, func(t *testing.T) {
			lib := fixtureLibrary(t)
			dropGoSum(t, lib, "example.com/plain ")
			t.Setenv("GOFLAGS", "-modcacherw "+goflags)

			_, err := licence.GoList{}.List(t.Context(), lib)
			require.ErrorIs(t, err, licence.ErrListing)

			problems, err := licence.Check(t.Context(),
				licence.Options{RepoPath: fixtureRepoPath, List: licence.GoList{}.List},
				[]licence.Target{{Dir: lib, File: "lib/go.mod", Module: "lib"}})
			require.NoError(t, err)

			require.Len(t, problems, 1)
			assert.Equal(t, "listing lib's dependencies failed", problems[0].Message)
			assert.Contains(
				t,
				problems[0].Detail,
				"missing go.sum entry for module providing package example.com/plain",
			)
		})
	}
}

// Every package importing a dependency that can't load carries its error, in every build; the detail lists each
// distinct error once, with the builds it occurred in.
func TestGoListReportsEachErrorOnce(t *testing.T) {
	lib := fixtureLibrary(t)
	require.NoError(t, os.WriteFile(filepath.Join(lib, "other.go"),
		[]byte("package lib\n\nimport _ \"example.com/repo/lib/sub\"\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(lib, "sub"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(lib, "sub", "sub.go"),
		[]byte("package sub\n\nimport _ \"example.com/plain\"\n"), 0o600))
	dropGoSum(t, lib, "example.com/plain ")

	problems, err := licence.Check(t.Context(), licence.Options{RepoPath: fixtureRepoPath, List: licence.GoList{}.List},
		[]licence.Target{{Dir: lib, File: "lib/go.mod", Module: "lib"}})
	require.NoError(t, err)

	require.Len(t, problems, 1)

	detail := problems[0].Detail
	assert.Equal(t, 1, strings.Count(detail, "missing go.sum entry for module providing package example.com/plain"),
		detail)
	assert.Contains(t, detail, "(darwin with cgo, darwin without cgo, linux with cgo, linux without cgo, "+
		"windows with cgo, windows without cgo)")
}

func TestGoListFailsWhenTheGoCommandDoes(t *testing.T) {
	lib := fixtureLibrary(t)
	require.NoError(t, os.WriteFile(filepath.Join(lib, "go.mod"), []byte("module\n"), 0o600))

	_, err := licence.GoList{}.List(t.Context(), lib)
	require.ErrorIs(t, err, licence.ErrListing)

	problems, err := licence.Check(t.Context(), licence.Options{RepoPath: fixtureRepoPath, List: licence.GoList{}.List},
		[]licence.Target{{Dir: lib, File: "lib/go.mod", Module: "lib"}})
	require.NoError(t, err)

	require.Len(t, problems, 1)
	assert.Equal(t, "listing lib's dependencies failed", problems[0].Message)
	assert.Contains(t, problems[0].Detail, "go.mod")
}

// A go list that outlives its timeout, as on a stalled module download, fails the listing as a problem; only the run's
// own context ending is an error.
func TestGoListTimesOut(t *testing.T) {
	stalled := filepath.Join(t.TempDir(), "go")
	require.NoError(t, os.WriteFile(stalled, []byte("#!/bin/sh\nexec sleep 30\n"), 0o700))

	lister := licence.GoList{Go: stalled, Timeout: 100 * time.Millisecond}

	_, err := lister.List(t.Context(), t.TempDir())
	require.ErrorIs(t, err, licence.ErrTimeout)

	problems, err := licence.Check(t.Context(), licence.Options{RepoPath: fixtureRepoPath, List: lister.List},
		[]licence.Target{{Dir: t.TempDir(), File: "lib/go.mod", Module: "lib"}})
	require.NoError(t, err)

	require.Len(t, problems, 1)
	assert.Equal(t, "listing lib's dependencies failed", problems[0].Message)
	assert.Contains(
		t,
		problems[0].Detail,
		"go list timed out: running go list for linux with cgo: listing took over 100ms",
	)
}

// dropGoSum removes the lines of lib's go.sum starting with prefix.
func dropGoSum(t *testing.T, lib, prefix string) {
	t.Helper()

	sum, err := os.ReadFile(filepath.Join(lib, "go.sum"))
	require.NoError(t, err)

	var kept []string

	for line := range strings.Lines(string(sum)) {
		if !strings.HasPrefix(line, prefix) {
			kept = append(kept, line)
		}
	}

	require.NoError(t, os.WriteFile(filepath.Join(lib, "go.sum"), []byte(strings.Join(kept, "")), 0o600))
}

// fixtureLibrary serves the fixture's dependencies from a file proxy, isolated from the user's go env and module cache
// for the rest of the test, and returns the library module's directory, tidied so its go.sum is complete.
func fixtureLibrary(t *testing.T) string {
	t.Helper()

	proxy := t.TempDir()
	gpl := text(t, "GPL-3.0")

	serveModule(
		t,
		proxy,
		"example.com/plain",
		map[string]string{"LICENSE": text(t, "MIT"), "plain.go": "package plain\n"},
	)
	serveModule(t, proxy, "example.com/winonly", map[string]string{"LICENSE": gpl, "winonly.go": "package winonly\n"})
	serveModule(
		t,
		proxy,
		"example.com/testonly",
		map[string]string{"LICENSE": gpl, "testonly.go": "package testonly\n"},
	)
	serveModule(t, proxy, "example.com/cgoonly", map[string]string{"LICENSE": gpl, "cgoonly.go": "package cgoonly\n"})
	serveModule(t, proxy, "example.com/nocgo", map[string]string{"LICENSE": gpl, "nocgo.go": "package nocgo\n"})
	serveModule(t, proxy, "example.com/cgodep",
		map[string]string{"LICENSE": gpl, "cgodep.go": "package cgodep\n\nimport \"C\"\n"})
	serveModule(t, proxy, fixtureRepoPath+"/sibling", map[string]string{"sibling.go": "package sibling\n"})

	t.Setenv("GOENV", "off")
	t.Setenv("GOPROXY", "file://"+filepath.ToSlash(proxy))
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOFLAGS", "-modcacherw")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOWORK", "off")

	lib := moduleDir(t, map[string]string{
		"go.mod": "module " + fixtureRepoPath + "/lib\n\ngo 1.27\n",
		"lib.go": "package lib\n\nimport (\n\t_ \"example.com/cgodep\"\n\t_ \"example.com/plain\"\n\t_ \"" +
			fixtureRepoPath + "/sibling\"\n)\n",
		"lib_windows.go": "package lib\n\nimport _ \"example.com/winonly\"\n",
		"lib_test.go":    "package lib\n\nimport _ \"example.com/testonly\"\n",
		"lib_cgo.go":     "//go:build darwin && cgo\n\npackage lib\n\nimport _ \"example.com/cgoonly\"\n",
		"lib_nocgo.go":   "//go:build !cgo\n\npackage lib\n\nimport _ \"example.com/nocgo\"\n",
	})

	cmd := exec.CommandContext(t.Context(), "go", "mod", "tidy")
	cmd.Dir = lib

	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "go mod tidy: %s", out)

	return lib
}

// serveModule adds path at v1.0.0, holding files and a go.mod, to the file proxy rooted at proxy.
func serveModule(t *testing.T, proxy, path string, files map[string]string) {
	t.Helper()

	const v = "v1.0.0"

	goMod := "module " + path + "\n\ngo 1.27\n"
	files["go.mod"] = goMod
	src := moduleDir(t, files)

	escaped, err := module.EscapePath(path)
	require.NoError(t, err)

	dir := filepath.Join(proxy, filepath.FromSlash(escaped), "@v")
	require.NoError(t, os.MkdirAll(dir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "list"), []byte(v+"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, v+".info"), fmt.Appendf(nil, `{"Version":%q}`, v), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, v+".mod"), []byte(goMod), 0o600))

	zip, err := os.Create(filepath.Join(dir, v+".zip"))
	require.NoError(t, err)
	require.NoError(t, modzip.CreateFromDir(zip, module.Version{Path: path, Version: v}, src))
	require.NoError(t, zip.Close())
}
