package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCompatibleInvocations runs every invocation of 0.1.0 the skill uses, in a repository whose workspace holds a
// local httphealth for docs to read without the network, and checks each JSON report still holds every field 0.1.0's
// report had.
func TestCompatibleInvocations(t *testing.T) {
	fixture := readFixture(t)

	for _, line := range compatInvocations(t) {
		t.Run(line, func(t *testing.T) {
			repo := docsWorkspace(t, gitRepo(t))
			t.Chdir(repo)

			args := strings.Fields(strings.ReplaceAll(line, "{dir}", filepath.Join(repo, "target")))

			out, err := run(t, args...)
			require.NoError(t, err)

			if args[0] == "new" && slices.Contains(args, "--json") {
				var got any

				require.NoError(t, json.Unmarshal([]byte(out), &got))
				assertShape(t, fixture, got, "report", false)
			}
		})
	}
}

// TestCompatibleReport writes the scaffold 0.1.0's report fixture describes and checks the report holds every field the
// fixture does, with the same type, arrays included.
func TestCompatibleReport(t *testing.T) {
	fixture := readFixture(t)
	repo := gitRepo(t)
	writeFile(t, repo, "go.work", "go 1.27\n")
	writeFile(t, repo, "services/demo-app/README.md", "# mine\n")
	t.Chdir(repo)

	out, err := run(t, "new", "--type", "http-service", "--layout", "unit", "--name", "demo-app",
		"--module", "example.com/acme/demo", "--json")
	require.NoError(t, err)

	var got any

	require.NoError(t, json.Unmarshal([]byte(out), &got))
	assertShape(t, fixture, got, "report", true)
}

// assertShape checks got holds every object key want holds, recursively, with a value of the same JSON type. Arrays
// compare their first elements; with full, an array want has elements in must have them in got too.
func assertShape(t *testing.T, want, got any, path string, full bool) {
	t.Helper()

	if !assert.Equal(t, reflect.TypeOf(want), reflect.TypeOf(got), "%s has the same type", path) {
		return
	}

	switch w := want.(type) {
	case map[string]any:
		g, _ := got.(map[string]any)

		for k, v := range w {
			if assert.Contains(t, g, k, "%s keeps the field", path) {
				assertShape(t, v, g[k], path+"."+k, full)
			}
		}
	case []any:
		g, _ := got.([]any)

		if len(w) == 0 {
			return
		}

		if len(g) == 0 {
			assert.False(t, full, "%s has elements", path)

			return
		}

		assertShape(t, w[0], g[0], path+"[0]", full)
	}
}

func readFixture(t *testing.T) any {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", "compat", "new-report-0.1.0.json"))
	require.NoError(t, err)

	var fixture any

	require.NoError(t, json.Unmarshal(data, &fixture))

	return fixture
}

func compatInvocations(t *testing.T) []string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", "compat", "invocations-0.1.0.txt"))
	require.NoError(t, err)

	var lines []string

	for line := range strings.SplitSeq(string(data), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			lines = append(lines, line)
		}
	}

	require.NotEmpty(t, lines)

	return lines
}

// gitRepo returns the root of a new git repository, with symbolic links in its path resolved as git resolves them.
func gitRepo(t *testing.T) string {
	t.Helper()

	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	out, err := exec.CommandContext(t.Context(), "git", "init", "-q", root).CombinedOutput()
	require.NoError(t, err, string(out))

	return root
}
