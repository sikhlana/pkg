package readme_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/readme"
)

// commandReadme is a command README that follows the command outline.
const commandReadme = "# cmd/foo\n" +
	"\n" +
	"foo does things.\n" +
	"\n" +
	"## Running\n" +
	"\n" +
	"```bash\n" +
	"go run example.com/cmd/foo@latest --help\n" +
	"go install example.com/cmd/foo@latest\n" +
	"```\n" +
	"\n" +
	"## Commands\n" +
	"\n" +
	"### bar\n" +
	"\n" +
	"Does bar.\n"

// want is a problem a test expects: its place and a part of its message.
type want struct {
	line, column int
	message      string
}

func TestLintLibrary(t *testing.T) {
	tests := []struct {
		name        string
		readme      string
		testHelpers bool
		want        []want
	}{
		{name: "conforming", readme: conforming},
		{
			name:   "configuration without a table",
			readme: replace(t, conforming, configTable, "None. libx has no Config.\n"),
		},
		{
			name:   "configuration table with another second column",
			readme: replace(t, conforming, "| Field | Type | Description |", "| Field | Kind | Description |"),
			want:   []want{{7, 1, "starting with Field has Type next"}},
		},
		{
			name:   "configuration table with another last column",
			readme: replace(t, conforming, "| Field | Type | Description |", "| Field | Type | Meaning |"),
			want:   []want{{7, 1, "starting with Field has Description last"}},
		},
		{
			name: "extra tables and subsections",
			readme: replace(
				t,
				replace(
					t,
					conforming,
					"## Exported Members\n",
					"### Modes\n\n| Mode | Effect |\n|---|---|\n| a | b |\n\n"+
						"## Exported Members\n",
				),
				"## Usage\n",
				"### Errors\n\n| Error | When |\n|---|---|\n| ErrX | Always. |\n\n## Usage\n",
			),
		},
		{
			name:   "no With fx",
			readme: replace(t, conforming, "### With fx\n\nList the Module.\n", ""),
			want:   []want{{17, 1, "## Usage has no ### With fx subsection"}},
		},
		{
			name:   "no Standalone",
			readme: replace(t, conforming, "### Standalone\n", "### Alone\n"),
			want:   []want{{17, 1, "## Usage has no ### Standalone subsection"}},
		},
		{
			name: "With fx before Standalone",
			readme: replace(t, replace(t, replace(t, conforming, "### Standalone\n", "### Swap\n"), "### With fx\n",
				"### Standalone\n"), "### Swap\n", "### With fx\n"),
			want: []want{{19, 1, "### With fx comes before ### Standalone"}},
		},
		{
			name: "topics anywhere under Usage",
			readme: replace(t, replace(t, replace(t, conforming,
				"### Standalone\n", "### Before\n\nText.\n\n### Standalone\n\n#### Inside standalone\n\nText.\n"),
				"### With fx\n", "### Between\n\nText.\n\n### With fx\n\n#### Inside with fx\n\nText.\n"),
				"List the Module.\n", "List the Module.\n\n### After\n\nText.\n"),
		},
		{
			name:   "two headings naming one topic",
			readme: conforming + "\n### Read-through\n\nA.\n\n#### read through\n\nB.\n",
			want:   []want{{34, 1, "#### read through names the same topic as line 30"}},
		},
		{
			name:        "a double without Test Helpers",
			readme:      conforming,
			testHelpers: true,
			want:        []want{{1, 1, "no ## Test Helpers section"}},
		},
		{
			name:   "Test Helpers without a double",
			readme: conforming + "\n## Test Helpers\n\nDoubles.\n",
			want:   []want{{30, 1, "## Test Helpers, but testing/libxtest holds no module"}},
		},
		{
			name:        "Test Helpers with a double",
			readme:      conforming + "\n## Test Helpers\n\nDoubles.\n",
			testHelpers: true,
		},
		{
			name:   "a backtick in a cell",
			readme: replace(t, conforming, "| New | Returns a Thing. |", "| New | Returns a `Thing`. |"),
			want:   []want{{15, 19, "a backtick in a table cell"}},
		},
		{
			name:   "a row with fewer columns",
			readme: replace(t, conforming, "| port | int | The port. |", "| port | int |"),
			want:   []want{{9, 1, "the row has 2 columns and its header 3"}},
		},
		{
			name:   "a row with more columns",
			readme: replace(t, conforming, "| port | int | The port. |", "| port | int | The port. | extra |"),
			want:   []want{{9, 1, "the row has 4 columns and its header 3"}},
		},
		{
			name:   "an escaped pipe is text",
			readme: replace(t, conforming, "| port | int | The port. |", `| port | int | One \| two. |`),
		},
		{
			name:   "no members table",
			readme: replace(t, conforming, "| Name | Description |", "| Symbol | Description |"),
			want:   []want{{11, 1, "## Exported Members has no table of Name and Description"}},
		},
		{
			name:   "an unknown section",
			readme: conforming + "\n## Extras\n\nMore.\n",
			want:   []want{{30, 1, "## Extras isn't in the outline"}},
		},
		{
			name: "sections out of order",
			readme: replace(t, replace(t, conforming, "## Configuration\n\n"+configTable+"\n", ""), "## Usage\n",
				"## Configuration\n\n"+configTable+"\n## Usage\n"),
			want: []want{{11, 1, "## Configuration comes before ## Exported Members in the outline"}},
		},
		{
			name:   "a repeated section",
			readme: conforming + "\n## Usage\n\nAgain.\n",
			want:   []want{{30, 1, "a second ## Usage section; the first is on line 17"}},
		},
		{
			name:   "a missing section",
			readme: replace(t, conforming, "## Configuration\n\n"+configTable+"\n", ""),
			want:   []want{{1, 1, "no ## Configuration section"}},
		},
		{
			name:   "no overview",
			readme: replace(t, conforming, "libx does one thing.\n\n", ""),
			want:   []want{{1, 1, "no overview paragraph after the title"}},
		},
		{
			name:   "no title",
			readme: replace(t, conforming, "# lib/libx\n\n", ""),
			want:   []want{{1, 1, "doesn't open with a level-1 title"}},
		},
		{
			name:   "a second title",
			readme: conforming + "\n# Again\n",
			want:   []want{{30, 1, "a second level-1 heading"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := newRepo(t)
			dir := newModule(t, root, "lib/libx", tt.readme)

			if tt.testHelpers {
				newModule(t, root, "testing/libxtest", "")
			}

			place, err := readme.Locate(dir)
			require.NoError(t, err)

			assertProblems(t, tt.want, readme.Lint(readme.Parse([]byte(tt.readme)), place))
		})
	}
}

func TestLintCommand(t *testing.T) {
	tests := []struct {
		name   string
		readme string
		want   []want
	}{
		{name: "conforming", readme: commandReadme},
		{
			name:   "no go install line",
			readme: replace(t, commandReadme, "go install example.com/cmd/foo@latest\n", ""),
			want:   []want{{5, 1, "## Running doesn't show the go install line"}},
		},
		{
			name:   "no subcommand",
			readme: replace(t, commandReadme, "### bar\n\n", ""),
			want:   []want{{12, 1, "## Commands has no ### subsection per subcommand"}},
		},
		{
			name:   "a library section",
			readme: commandReadme + "\n## Usage\n\nText.\n",
			want:   []want{{18, 1, "## Usage isn't in the outline, whose sections are ## Running, ## Commands"}},
		},
		{
			name:   "no Running",
			readme: replace(t, commandReadme, "## Running\n", "Running:\n"),
			want:   []want{{1, 1, "no ## Running section"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newModule(t, newRepo(t), "cmd/foo", tt.readme)

			place, err := readme.Locate(dir)
			require.NoError(t, err)

			assertProblems(t, tt.want, readme.Lint(readme.Parse([]byte(tt.readme)), place))
		})
	}
}

func TestLintTool(t *testing.T) {
	dir := newModule(t, newRepo(t), "tools/release", "Anything at all.\n")

	place, err := readme.Locate(dir)
	require.NoError(t, err)

	assert.Empty(t, readme.Lint(readme.Parse([]byte("Anything at all.\n")), place))
}

// configTable is conforming's Configuration table.
const configTable = "| Field | Type | Description |\n" +
	"|-------|------|-------------|\n" +
	"| port | int | The port. |\n"

// replace returns s with old replaced by new, failing when s doesn't hold old exactly once.
func replace(t *testing.T, s, old, with string) string {
	t.Helper()

	require.Equal(t, 1, strings.Count(s, old), "the fixture holds %q once", old)

	return strings.Replace(s, old, with, 1)
}

func assertProblems(t *testing.T, want []want, got []readme.Problem) {
	t.Helper()

	if !assert.Len(t, got, len(want), "problems: %+v", got) {
		return
	}

	for i, w := range want {
		assert.Equal(t, w.line, got[i].Line, "problem %d: %s", i, got[i].Message)
		assert.Equal(t, w.column, got[i].Column, "problem %d: %s", i, got[i].Message)
		assert.Contains(t, got[i].Message, w.message)
	}
}
