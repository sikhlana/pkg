package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/baked"
	"go.saifmahmud.name/pkg/cmd/pkg/internal/docs"
)

// healthReadme is the README of the local httphealth docsWorkspace writes.
const healthReadme = "# http/httphealth\n\nProbes.\n\n## Configuration\n\nNone.\n\n## Exported Members\n\n" +
	"| Name | Description |\n|------|-------------|\n| Module | The module. |\n\n## Usage\n\n### Standalone\n\n" +
	"Serve the probes.\n\n### With fx\n\nList the Module.\n\n## Test Helpers\n\nDoubles.\n"

func TestDocsListsModulesOffline(t *testing.T) {
	t.Setenv("GOPROXY", "off")
	t.Chdir(t.TempDir())

	out, err := run(t, "docs")
	require.NoError(t, err)

	for _, m := range baked.Modules() {
		assert.Contains(t, out, m.Package+"  "+m.Path+"\n    "+m.Overview+"\n")
	}

	assert.NotContains(t, out, "cmd/pkg", "commands aren't listed")
}

func TestDocsLayout(t *testing.T) {
	t.Chdir(t.TempDir())

	out, err := run(t, "docs", "layout")
	require.NoError(t, err)

	for _, want := range []string{
		"InfrastructureModules", "DomainModules", "ServiceModules", "internal/public", "internal/private",
		"**A domain module**", "**A handler**", "**A server**", "**A command**", "**Request id**",
		"**Operator config for a cli-tool**", `**A new "use X, not Y" rule**`,
	} {
		assert.Contains(t, out, want)
	}
}

func TestDocsUsageAndPlacement(t *testing.T) {
	root := docsWorkspace(t, t.TempDir())
	t.Chdir(root)

	out, err := run(t, "docs", "httphealth")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "## Usage\n\n### Standalone\n"), out)
	assert.NotContains(t, out, "Doubles.")
	assert.Contains(
		t,
		out,
		"\n## In a pkg new scaffold\n\nReadiness checks go in DomainModules() in internal/app/app.go",
	)

	out, err = run(t, "docs", "go.saifmahmud.name/pkg/http/httphealth", "with-fx")
	require.NoError(t, err)
	assert.Equal(t, "### With fx\n\nList the Module.\n", out, "a topic has no placement")

	out, err = run(t, "docs", "httphealth", "--section", "test-helpers")
	require.NoError(t, err)
	assert.Equal(t, "## Test Helpers\n\nDoubles.\n", out)
}

func TestDocsUnknownModule(t *testing.T) {
	_, err := run(t, "docs", "httphealthz")
	require.ErrorIs(t, err, docs.ErrUnknownModule)
	assert.ErrorContains(t, err, "pkg docs alone lists them")
}

// docsWorkspace writes, in dir, a workspace using a local httphealth, so pkg docs resolves it without the network, and
// returns dir.
func docsWorkspace(t *testing.T, dir string) string {
	t.Helper()

	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOWORK", "")
	t.Setenv("GOTOOLCHAIN", "local")

	writeFile(t, dir, "go.work", "go 1.27\n\nuse ./httphealth\n")
	writeFile(
		t,
		dir,
		filepath.Join("httphealth", "go.mod"),
		"module go.saifmahmud.name/pkg/http/httphealth\n\ngo 1.27\n",
	)
	writeFile(t, dir, filepath.Join("httphealth", "README.md"), healthReadme)

	return dir
}
