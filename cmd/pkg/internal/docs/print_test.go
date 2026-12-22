package docs_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/mod/modfile"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/docs"
	"go.saifmahmud.name/pkg/cmd/pkg/internal/readme"
)

// routerReadme has topics before, between and after Standalone and With fx, and inside them.
const routerReadme = "# http/httprouter\n" +
	"\n" +
	"Routes.\n" +
	"\n" +
	"## Configuration\n" +
	"\n" +
	"| Field | Type | Description |\n|-------|------|-------------|\n| port | int | The port. |\n" +
	"\n" +
	"### Modes\n" +
	"\n" +
	"Modes text.\n" +
	"\n" +
	"## Exported Members\n" +
	"\n" +
	"| Name | Description |\n|------|-------------|\n| Module | The module. |\n" +
	"\n" +
	"## Usage\n" +
	"\n" +
	"Usage intro.\n" +
	"\n" +
	"### Precognition\n" +
	"\n" +
	"Precognition text.\n" +
	"\n" +
	"```bash\n# a comment, not a heading\n```\n" +
	"\n" +
	"### Standalone\n" +
	"\n" +
	"Standalone text.\n" +
	"\n" +
	"### Binding\n" +
	"\n" +
	"Binding text.\n" +
	"\n" +
	"### With fx\n" +
	"\n" +
	"With fx text.\n" +
	"\n" +
	"#### Read-through\n" +
	"\n" +
	"Read-through text.\n" +
	"\n" +
	"##### Deeper\n" +
	"\n" +
	"Deeper text.\n" +
	"\n" +
	"#### Errors\n" +
	"\n" +
	"Errors text.\n" +
	"\n" +
	"### After\n" +
	"\n" +
	"After text.\n" +
	"\n" +
	"## Test Helpers\n" +
	"\n" +
	"Doubles.\n"

func TestPrintUsage(t *testing.T) {
	out, usage := printDocs(t, routerReadme, "", "")

	assert.True(t, usage)
	assert.True(t, strings.HasPrefix(out, "## Usage\n"), out)
	assert.Contains(t, out, "Precognition text.")
	assert.Contains(t, out, "After text.\n")
	assert.NotContains(t, out, "Doubles.")
	assert.NotContains(t, out, "Modes text.")
}

func TestPrintTopic(t *testing.T) {
	tests := []struct {
		topic string
		want  string
	}{
		{
			topic: "precognition",
			want:  "### Precognition\n\nPrecognition text.\n\n```bash\n# a comment, not a heading\n```\n",
		},
		{topic: "Standalone", want: "### Standalone\n\nStandalone text.\n"},
		{topic: "with-fx", want: "### With fx\n\nWith fx text.\n\n#### Read-through\n\nRead-through text.\n\n" +
			"##### Deeper\n\nDeeper text.\n\n#### Errors\n\nErrors text.\n"},
		{topic: "read through", want: "#### Read-through\n\nRead-through text.\n\n##### Deeper\n\nDeeper text.\n"},
		{topic: "READ-THROUGH", want: "#### Read-through\n\nRead-through text.\n\n##### Deeper\n\nDeeper text.\n"},
		{topic: "after", want: "### After\n\nAfter text.\n"},
	}

	for _, tt := range tests {
		t.Run(tt.topic, func(t *testing.T) {
			out, usage := printDocs(t, routerReadme, tt.topic, "")
			assert.False(t, usage)
			assert.Equal(t, tt.want, out)
		})
	}
}

func TestPrintUnknownTopic(t *testing.T) {
	_, err := docs.Print(&bytes.Buffer{}, []byte(routerReadme), "caching", "")
	require.ErrorIs(t, err, docs.ErrUnknownTopic)
	assert.ErrorContains(t, err, "\"caching\"; the headings under Usage are:\n  ### Precognition\n  ### Standalone\n"+
		"  ### Binding\n  ### With fx\n  #### Read-through\n  ##### Deeper\n  #### Errors\n  ### After")
}

func TestPrintSection(t *testing.T) {
	tests := []struct {
		section string
		want    string
	}{
		{
			section: "configuration",
			want: "## Configuration\n\n| Field | Type | Description |\n|-------|------|-------------|\n" +
				"| port | int | The port. |\n\n### Modes\n\nModes text.\n",
		},
		{section: "Exported Members", want: "## Exported Members\n\n| Name | Description |\n|------|-------------|\n" +
			"| Module | The module. |\n"},
		{section: "exported-members", want: "## Exported Members\n\n| Name | Description |\n|------|-------------|\n" +
			"| Module | The module. |\n"},
		{section: "test-helpers", want: "## Test Helpers\n\nDoubles.\n"},
	}

	for _, tt := range tests {
		t.Run(tt.section, func(t *testing.T) {
			out, usage := printDocs(t, routerReadme, "", tt.section)
			assert.False(t, usage)
			assert.Equal(t, tt.want, out)
		})
	}
}

func TestPrintSectionErrors(t *testing.T) {
	_, err := docs.Print(&bytes.Buffer{}, []byte(routerReadme), "", "usage")
	require.ErrorIs(t, err, docs.ErrUnknownSection)

	_, err = docs.Print(&bytes.Buffer{}, []byte(usageOf("v1")), "", "test-helpers")
	require.ErrorIs(t, err, docs.ErrNoSection)
	require.ErrorContains(t, err, "## Test Helpers")

	_, err = docs.Print(&bytes.Buffer{}, []byte(routerReadme), "binding", "configuration")
	require.ErrorIs(t, err, docs.ErrTopicAndSection)
}

func TestPrintWithoutUsage(t *testing.T) {
	old := "# cli\n\nOld README.\n\n## Example\n\nCall Main.\n"

	for _, topic := range []string{"", "example"} {
		out, usage := printDocs(t, old, topic, "")
		assert.False(t, usage)
		assert.Equal(
			t,
			"pkg docs: this README predates the outline and has no Usage section, so here it is whole.\n\n"+old,
			out,
		)
	}
}

// TestPrintEveryLintedReadme prints, from every module README of this repository that pkg readme lint accepts, the
// Usage section, each heading under Usage, and each section --section names that the README has.
func TestPrintEveryLintedReadme(t *testing.T) {
	root, err := readme.FindRoot(".")
	if err != nil {
		t.Skip("not inside the repository: ", err)
	}

	data, err := os.ReadFile(filepath.Join(root, readme.WorkFile))
	require.NoError(t, err)

	work, err := modfile.ParseWork(readme.WorkFile, data, nil)
	require.NoError(t, err)

	checked := 0

	for _, use := range work.Use {
		place, locateErr := readme.Locate(filepath.Join(root, filepath.FromSlash(use.Path)))
		require.NoError(t, locateErr)

		if place.Outline != readme.Library {
			continue
		}

		source, readErr := os.ReadFile(filepath.Join(place.Dir, readme.File))
		require.NoError(t, readErr)

		doc := readme.Parse(source)

		if len(readme.Lint(doc, place)) > 0 {
			continue
		}

		checked++

		printsReadme(t, place.Rel, doc, source)
	}

	assert.Positive(t, checked)
}

func printsReadme(t *testing.T, rel string, doc *readme.Document, source []byte) {
	t.Helper()

	usage, ok := doc.Section(readme.Usage)
	require.True(t, ok, rel)

	out, printed := printDocs(t, string(source), "", "")
	assert.True(t, printed, rel)
	assert.Equal(t, strings.TrimRight(doc.Text(usage), "\n")+"\n", out, rel)

	for _, h := range doc.Under(usage) {
		topic, _ := printDocs(t, string(source), h.Text, "")
		assert.Contains(t, topic, h.Text, "%s: %s", rel, h.Text)
	}

	for _, name := range docs.Sections() {
		if _, has := doc.Section(name); has {
			section, _ := printDocs(t, string(source), "", name)
			assert.Contains(t, section, "## "+name+"\n", "%s: %s", rel, name)
		}
	}
}

func printDocs(t *testing.T, source, topic, section string) (string, bool) {
	t.Helper()

	var out bytes.Buffer

	usage, err := docs.Print(&out, []byte(source), topic, section)
	require.NoError(t, err)

	return out.String(), usage
}
