package mise_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/tools/release/internal/fixture"
	"go.saifmahmud.name/pkg/tools/release/internal/mise"
)

var errNotInstalled = errors.New("not installed")

func TestPins(t *testing.T) {
	pins, err := mise.Pins([]byte("min_version = \"2026.12.3\"\n\n[tools]\nbuf = \"1.75.0\"\n" +
		"\"go:go.uber.org/mock/mockgen\" = { version = \"v0.6.0\" }\n"))
	require.NoError(t, err)

	assert.Equal(t, map[string]any{
		"buf":                         "1.75.0",
		"go:go.uber.org/mock/mockgen": map[string]any{"version": "v0.6.0"},
	}, pins)
}

func TestPinsOfAMissingFile(t *testing.T) {
	pins, err := mise.Pins(nil)
	require.NoError(t, err)

	assert.Empty(t, pins)
}

func TestPinsRejectsInvalidTOML(t *testing.T) {
	_, err := mise.Pins([]byte("[tools\n"))
	require.ErrorContains(t, err, "parsing mise.toml")
}

func TestBinaryName(t *testing.T) {
	for key, want := range map[string]string{
		"buf":                         "buf",
		"golangci-lint":               "golangci-lint",
		"go:go.uber.org/mock/mockgen": "mockgen",
		"go:golang.org/x/tools/go/analysis/passes/modernize/cmd/modernize": "modernize",
		"aqua:rhysd/actionlint":                               "actionlint",
		"go:github.com/goreleaser/goreleaser/v2":              "goreleaser",
		"go:github.com/golang-migrate/migrate/v4/cmd/migrate": "migrate",
		"go:gopkg.in/foo/bar.v1":                              "bar",
	} {
		assert.Equal(t, want, mise.BinaryName(key), key)
	}
}

func TestIsGoBackend(t *testing.T) {
	assert.True(t, mise.IsGoBackend("go:go.uber.org/mock/mockgen"))
	assert.False(t, mise.IsGoBackend("golangci-lint"))
	assert.False(t, mise.IsGoBackend("aqua:rhysd/actionlint"))
}

// goBinary returns a Go executable: the running test binary.
func goBinary(t *testing.T) string {
	t.Helper()

	p, err := os.Executable()
	require.NoError(t, err)

	return p
}

func TestGoBinariesKeepsOnlyGoBuiltTools(t *testing.T) {
	paths := map[string]string{"mockgen": goBinary(t), "buf": goBinary(t), "shellcheck": fixture.NotGoExecutable(t)}

	binaries, err := mise.GoBinaries(t.Context(), map[string]any{
		"go:go.uber.org/mock/mockgen": "v0.6.0",
		"buf":                         "1.75.0",
		"shellcheck":                  "0.12.0",
	}, func(_ context.Context, name string) (string, error) { return paths[name], nil })
	require.NoError(t, err)

	assert.Equal(t, []mise.Binary{{Name: "buf", Path: goBinary(t)}, {Name: "mockgen", Path: goBinary(t)}}, binaries)
}

func TestGoBinariesFailsOnAToolThatDoesntResolve(t *testing.T) {
	_, err := mise.GoBinaries(t.Context(), map[string]any{"buf": "1.75.0"},
		func(context.Context, string) (string, error) { return "", errNotInstalled })
	require.ErrorIs(t, err, errNotInstalled)
}

func TestGoBinariesFailsOnATruncatedBinary(t *testing.T) {
	data, err := os.ReadFile(goBinary(t))
	require.NoError(t, err)

	truncated := filepath.Join(t.TempDir(), "buf")
	require.NoError(t, os.WriteFile(truncated, data[:len(data)/2], 0o700))

	_, err = mise.GoBinaries(t.Context(), map[string]any{"buf": "1.75.0"},
		func(context.Context, string) (string, error) { return truncated, nil })
	require.ErrorContains(t, err, "reading buf's binary")
}

func TestGoBinariesFailsOnAScript(t *testing.T) {
	script := filepath.Join(t.TempDir(), "buf")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\n"), 0o700))

	_, err := mise.GoBinaries(t.Context(), map[string]any{"buf": "1.75.0"},
		func(context.Context, string) (string, error) { return script, nil })
	require.ErrorContains(t, err, "reading buf's binary", "only an executable without Go's build info is skipped")
}

func TestGoBinariesFailsOnAMissingBinary(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "buf")

	_, err := mise.GoBinaries(t.Context(), map[string]any{"buf": "1.75.0"},
		func(context.Context, string) (string, error) { return missing, nil })
	require.ErrorIs(t, err, fs.ErrNotExist)
	require.ErrorContains(t, err, "reading buf's binary")
}

func TestGoBinariesFailsOnAnUnreadableBinary(t *testing.T) {
	unreadable := filepath.Join(t.TempDir(), "buf")
	require.NoError(t, os.WriteFile(unreadable, []byte("#!/bin/sh\n"), 0o000))

	if f, err := os.Open(unreadable); err == nil {
		_ = f.Close()

		t.Skip("running as a user who can read any file")
	}

	_, err := mise.GoBinaries(t.Context(), map[string]any{"buf": "1.75.0"},
		func(context.Context, string) (string, error) { return unreadable, nil })
	require.ErrorIs(t, err, fs.ErrPermission)
	require.ErrorContains(t, err, "reading buf's binary")
}

func TestWhichRunsMiseInTheDirectory(t *testing.T) {
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "mise"),
		[]byte("#!/bin/sh\necho \"$PWD/$1/$2\"\n"), 0o700))
	t.Setenv("PATH", bin)

	dir := t.TempDir()

	p, err := mise.Which(dir)(t.Context(), "buf")
	require.NoError(t, err)

	assert.Equal(t, dir+"/which/buf", p)
}

func TestWhichFails(t *testing.T) {
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "mise"),
		[]byte("#!/bin/sh\necho 'buf is not installed' >&2\nexit 1\n"), 0o700))
	t.Setenv("PATH", bin)

	_, err := mise.Which(t.TempDir())(t.Context(), "buf")
	require.ErrorContains(t, err, "finding buf with mise which")
	require.ErrorContains(t, err, "buf is not installed")
}
