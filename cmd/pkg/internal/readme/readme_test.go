package readme_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/readme"
)

func TestParseHeadings(t *testing.T) {
	doc := readme.Parse([]byte(conforming))

	var got []string

	for _, h := range doc.Headings {
		got = append(got, h.Text)
	}

	// The shell comment in Standalone's fenced block isn't a heading.
	assert.Equal(t, []string{"lib/libx", "Configuration", "Exported Members", "Usage", "Standalone", "With fx"}, got)
	assert.Equal(t, []int{1, 5, 11, 17, 19, 26}, []int{
		doc.Headings[0].Line, doc.Headings[1].Line, doc.Headings[2].Line,
		doc.Headings[3].Line, doc.Headings[4].Line, doc.Headings[5].Line,
	})
}

func TestParseHeadingText(t *testing.T) {
	doc := readme.Parse([]byte("# t\n\no\n\n## The `Provide` *helper*\n"))

	require.Len(t, doc.Headings, 2)
	assert.Equal(t, "The Provide helper", doc.Headings[1].Text)
}

func TestSectionText(t *testing.T) {
	doc := readme.Parse([]byte(conforming))

	usage, ok := doc.Section(readme.Usage)
	require.True(t, ok)

	under := doc.Under(usage)
	require.Len(t, under, 2)

	assert.Equal(
		t,
		"### Standalone\n\n```bash\n# not a heading\ngo get example.com/lib/libx\n```\n\n",
		doc.Text(under[0]),
	)
	assert.Equal(t, "### With fx\n\nList the Module.\n", doc.Text(under[1]))
	assert.Equal(t, conforming[len("# lib/libx\n\nlibx does one thing.\n\n## Configuration\n\n"+configTable+"\n"+
		"## Exported Members\n\n| Name | Description |\n|------|-------------|\n| New | Returns a Thing. |\n\n"):],
		doc.Text(usage))

	_, ok = doc.Section(readme.TestHelpers)
	assert.False(t, ok)
}

func TestTablesIn(t *testing.T) {
	doc := readme.Parse([]byte(conforming))

	members, ok := doc.Section(readme.ExportedMembers)
	require.True(t, ok)

	tables := doc.TablesIn(members)
	require.Len(t, tables, 1)
	assert.Equal(t, []string{"Name", "Description"}, tables[0].Header)
	assert.Equal(t, []readme.Row{{Line: 13, Columns: 2}, {Line: 15, Columns: 2}}, tables[0].Rows)
}

func TestTopic(t *testing.T) {
	assert.Equal(t, readme.Topic("Read-through"), readme.Topic("read through"))
	assert.Equal(t, "with-fx", readme.Topic(" With fx "))
	assert.NotEqual(t, readme.Topic("Readthrough"), readme.Topic("Read through"))
}

func TestOverview(t *testing.T) {
	doc := readme.Parse(
		[]byte("# t\n\nUses [codec](../codec/README.md) for `JSON`,\nby default.\n\n## Configuration\n"),
	)
	assert.Equal(t, "Uses codec for JSON, by default.", doc.Overview)

	assert.Empty(t, readme.Parse([]byte("# t\n\n## Configuration\n")).Overview)
}
