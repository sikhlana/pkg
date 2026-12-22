package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/scaffold"
)

func TestNewJSONReport(t *testing.T) {
	repo := gitRepo(t)
	writeFile(t, repo, "services/svc/README.md", "# mine\n")
	t.Chdir(repo)

	out, err := run(t, "new", "--type", "http-service", "--layout", "unit", "--name", "svc", "--module",
		"example.com/mono/svc", "--json")
	require.NoError(t, err)

	var report scaffold.Report

	require.NoError(t, json.Unmarshal([]byte(out), &report), "one JSON document")
	assert.Equal(t, filepath.Join(repo, "services", "svc"), report.Dir)
	assert.Contains(t, report.Written, "go.mod")
	assert.Equal(t, []string{"README.md"}, report.Skipped)
	assert.Len(t, report.RootAdditions, 4)
	assert.NotEmpty(t, report.Steps)
}

func TestNewText(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "svc")

	out, err := run(t, "new", "--type", "cli-tool", "--name", "svc", "--module", "example.com/svc", "--dir", dir)
	require.NoError(t, err)
	assert.Contains(t, out, "pkg new: cli-tool, standalone, in ")
	assert.FileExists(t, filepath.Join(dir, "go.mod"))
}

func TestNewRequiresInputs(t *testing.T) {
	_, err := run(t, "new", "--type", "cli-tool", "--name", "svc")
	require.ErrorContains(t, err, `required flag(s) "module" not set`)

	_, err = run(t, "new", "--type", "cli-tool", "--name", "Svc", "--module", "example.com/svc", "--dir", t.TempDir())
	require.ErrorIs(t, err, scaffold.ErrInvalidName)
}
