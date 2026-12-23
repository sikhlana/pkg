package plan_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/tools/release/internal/git"
	"go.saifmahmud.name/pkg/tools/release/internal/plan"
)

const basePins = `min_version = "2026.12.3"

[tools]
golangci-lint = "2.15.0"
"go:go.uber.org/mock/mockgen" = "v0.6.0"
"go:golang.org/x/vuln/cmd/govulncheck" = "v1.10.0"
buf = "1.75.0"
shellcheck = "0.12.0"
`

func TestBumpedTools(t *testing.T) {
	for name, tc := range map[string]struct {
		head             string
		goVersionChanged bool
		want             []string
	}{
		"nothing changed": {head: basePins, want: nil},
		"one go: tool bumped": {
			head: bump(`"v0.6.0"`, `"v0.7.0"`),
			want: []string{"mockgen"},
		},
		"a prebuilt tool bumped": {
			head: bump(`"1.75.0"`, `"1.76.0"`),
			want: nil,
		},
		"a go: tool added": {
			head: basePins + "\"go:google.golang.org/protobuf/cmd/protoc-gen-go\" = \"v1.36.12\"\n",
			want: []string{"protoc-gen-go"},
		},
		"a prebuilt tool added": {
			head: basePins + "actionlint = \"1.7.12\"\n",
			want: nil,
		},
		"a go: tool removed": {
			head: bump("\"go:go.uber.org/mock/mockgen\" = \"v0.6.0\"\n", ""),
			want: nil,
		},
		"a pin removed": {
			head: bump("buf = \"1.75.0\"\n", ""),
			want: nil,
		},
		"a setting changed": {
			head: bump("2026.12.3", "2026.12.4"),
			want: nil,
		},
		".go-version changed": {
			head:             basePins,
			goVersionChanged: true,
			want:             []string{"govulncheck", "mockgen"},
		},
		".go-version changed beside a prebuilt bump": {
			head:             bump(`"0.12.0"`, `"0.13.0"`),
			goVersionChanged: true,
			want:             []string{"govulncheck", "mockgen"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := plan.BumpedTools([]byte(basePins), []byte(tc.head), tc.goVersionChanged)
			require.NoError(t, err)

			assert.Equal(t, tc.want, got)
		})
	}
}

func TestBumpedToolsWithoutABaseFile(t *testing.T) {
	got, err := plan.BumpedTools(nil, []byte(basePins), false)
	require.NoError(t, err)

	assert.Equal(t, []string{"govulncheck", "mockgen"}, got, "every go: pin is added, and no prebuilt one is named")
}

func TestBumpedToolsRejectsInvalidTOML(t *testing.T) {
	_, err := plan.BumpedTools([]byte(basePins), []byte("[tools\n"), false)
	require.ErrorContains(t, err, "reading HEAD's pins: parsing mise.toml")
}

func TestBumpedToolsRejectsInvalidBaseTOML(t *testing.T) {
	_, err := plan.BumpedTools([]byte("[tools\n"), []byte(basePins), false)
	require.ErrorContains(t, err, "reading the merge base's pins: parsing mise.toml")
}

func TestToolsReadsTheMergeBase(t *testing.T) {
	f := setup(t)
	f.Write("mise.toml", basePins)
	f.Commit("Pin tools")
	f.Git("switch", "--quiet", "main")
	f.Git("merge", "--quiet", "--ff-only", "feature")
	f.Git("switch", "--quiet", "feature")
	f.Write("mise.toml", bump(`"v1.10.0"`, `"v1.11.0"`))
	f.Write(".go-version", "1.27\n\n")

	_, change := diff(t, f)

	repo, err := git.Open(t.Context(), f.Root)
	require.NoError(t, err)

	tools, err := plan.Tools(t.Context(), repo, change)
	require.NoError(t, err)

	assert.Equal(t, []string{"govulncheck", "mockgen"}, tools)
}

func TestToolsWithoutMiseFile(t *testing.T) {
	f := setup(t)
	f.Write("logger/extra.go", "package logger\n")

	_, change := diff(t, f)

	repo, err := git.Open(t.Context(), f.Root)
	require.NoError(t, err)

	tools, err := plan.Tools(t.Context(), repo, change)
	require.NoError(t, err)

	assert.Empty(t, tools)
}

// bump returns basePins with old replaced by replacement.
func bump(old, replacement string) string {
	return strings.Replace(basePins, old, replacement, 1)
}
