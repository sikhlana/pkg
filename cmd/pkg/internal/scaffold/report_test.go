package scaffold_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/baked"
	"go.saifmahmud.name/pkg/cmd/pkg/internal/scaffold"
)

func TestReportStepsForHTTPService(t *testing.T) {
	plan, result := write(t, scaffold.Options{
		Type:   "http-service",
		Layout: "standalone",
		Name:   "svc",
		Module: "example.com/svc",
		Dir:    t.TempDir(),
	}, t.TempDir())

	report := plan.Report(result)

	var names []string

	commands := map[string]string{}

	for _, s := range report.Steps {
		names = append(names, s.Name)
		commands[s.Name] = strings.Join(s.Commands, "\n")

		assert.Equal(t, plan.Dir, s.Dir, "a standalone scaffold runs %s in its directory", s.Name)
		assert.NotEmpty(t, s.Note, s.Name)
	}

	assert.Equal(
		t,
		[]string{"tools", "fetch", "generate", "fix", "lint", "test", "scan", "smoke", "tidy", "report"},
		names,
	)
	assert.Contains(t, commands["fetch"], "go.saifmahmud.name/pkg/http/httprouter@latest")
	assert.Equal(t, "make generate", commands["generate"])
	assert.Equal(t, "make lint", commands["lint"])
	assert.Equal(t, "make build test\nmake test-short", commands["test"])
	assert.Equal(t, "make vulncheck", commands["scan"])
	assert.Contains(t, commands["smoke"], `"$bin" serve`)
	assert.Contains(t, commands["smoke"], "curl -i localhost:9090/readyz")
	assert.NotContains(t, commands["smoke"], "hello\n", "none of a command-line tool's")
	assert.NotContains(t, commands["smoke"], `"$bin" hello`, "none of a command-line tool's")
	assert.Empty(t, report.RootAdditions)
}

func TestReportStepsForCLITool(t *testing.T) {
	plan, result := write(t, scaffold.Options{
		Type:   "cli-tool",
		Layout: "standalone",
		Name:   "tool",
		Module: "example.com/tool",
		Dir:    t.TempDir(),
	}, t.TempDir())

	for _, s := range plan.Report(result).Steps {
		joined := strings.Join(s.Commands, "\n")

		assert.NotContains(t, joined, "http", "%s has none of an HTTP service's commands", s.Name)
		assert.NotContains(t, joined, "configloader", "%s fetches no config module", s.Name)

		if s.Name == "smoke" {
			assert.Contains(t, joined, `"$bin" hello`)
		}
	}
}

func TestReportUnitRunsToolsAtRoot(t *testing.T) {
	root := gitRepo(t)

	plan, result := write(t, scaffold.Options{
		Type:   "cli-tool",
		Layout: "unit",
		Name:   "tool",
		Module: "example.com/mono/tool",
	}, root)

	steps := plan.Report(result).Steps
	require.NotEmpty(t, steps)
	assert.Equal(t, root, steps[0].Dir, "mise reads the repository's root files")
	assert.Equal(t, plan.Dir, steps[1].Dir)
}

// TestToolVersionsOfTheRelease checks a scaffold declares the Go version and pins the tool versions baked into this
// release, and fetches this repository's modules at their newest release.
func TestToolVersionsOfTheRelease(t *testing.T) {
	dir := t.TempDir()

	plan, result := write(t, scaffold.Options{
		Type:   "http-service",
		Layout: "standalone",
		Name:   "svc",
		Module: "example.com/svc",
		Dir:    dir,
	}, t.TempDir())

	assert.Equal(t, baked.GoVersion+"\n", read(t, dir, ".go-version"))
	assert.Contains(t, read(t, dir, "go.mod"), "\ngo "+baked.GoVersion+"\n")
	assert.Contains(t, read(t, dir, "mise.toml"),
		`golangci-lint = "`+strings.TrimPrefix(baked.GolangciLintVersion, "v")+`"`)
	assert.Contains(t, read(t, dir, "mise.toml"), `modernize" = "`+baked.ModernizeVersion+`"`)

	var fetch []string

	for _, s := range plan.Report(result).Steps {
		if s.Name == "fetch" {
			fetch = s.Commands
		}
	}

	require.Len(t, fetch, 5)
	assert.Equal(t, "go get -tool go.uber.org/mock/mockgen@"+baked.MockgenVersion, fetch[2])
	assert.Equal(t, "go get -tool golang.org/x/vuln/cmd/govulncheck@"+baked.GovulncheckVersion, fetch[3])

	for _, arg := range strings.Fields(fetch[1])[2:] {
		assert.True(t, strings.HasPrefix(arg, "go.saifmahmud.name/pkg/"), "%s is this repository's", arg)
		assert.True(t, strings.HasSuffix(arg, "@latest"), "%s resolves at fetch time", arg)
	}
}

func TestReportText(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "AGENTS.md", "# Mine\n")

	plan, result := write(t, scaffold.Options{
		Type:   "cli-tool",
		Layout: "standalone",
		Name:   "tool",
		Module: "example.com/tool",
		Dir:    dir,
	}, t.TempDir())

	var out bytes.Buffer

	require.NoError(t, plan.Report(result).WriteText(&out))
	assert.Contains(t, out.String(), "pkg new: cli-tool, standalone, in "+plan.Dir+"\n")
	assert.Contains(t, out.String(), "\nSkipped 1 that already existed:\n  AGENTS.md\n")
	assert.Contains(t, out.String(), "\n     make vulncheck\n")
}
