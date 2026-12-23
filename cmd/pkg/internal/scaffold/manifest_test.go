package scaffold_test

import (
	"io/fs"
	"path"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/scaffold"
)

// TestManifestMatchesTemplates finds every manifest entry's template in the embedded tree, and every embedded template
// in the manifest, so a template git ignores, and so missing from a checkout, fails here.
func TestManifestMatchesTemplates(t *testing.T) {
	embedded := map[string]bool{}

	err := fs.WalkDir(scaffold.Templates, "templates", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			embedded[strings.TrimPrefix(p, "templates/")] = true
		}

		return err
	})
	require.NoError(t, err)

	used := map[string]bool{}

	for _, e := range scaffold.Manifest() {
		if e.Template == "" {
			assert.NotEmpty(t, e.Link, "%s is a link or a template", e.Output)

			continue
		}

		assert.True(t, embedded[e.Template], "%s is embedded", e.Template)
		assert.Equal(t, ".tmpl", path.Ext(e.Template), "%s is stored as .tmpl", e.Template)
		used[e.Template] = true
	}

	for p := range embedded {
		assert.True(t, used[p], "the manifest uses %s", p)
	}
}

// TestManifestOutputsAreUnique checks each variant and layout gets every output path once.
func TestManifestOutputsAreUnique(t *testing.T) {
	for _, v := range scaffold.Variants() {
		for _, l := range scaffold.Layouts() {
			seen := map[string]bool{}

			for _, e := range scaffold.Manifest() {
				if !e.Includes(v, l) {
					continue
				}

				assert.False(t, seen[e.Output], "%s %s gets %s once", v, l, e.Output)
				assert.False(t, path.IsAbs(e.Output) || strings.HasPrefix(e.Output, ".."), "%s stays inside", e.Output)
				seen[e.Output] = true
			}
		}
	}
}
