package readme_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/readme"
)

func TestLocate(t *testing.T) {
	root := newRepo(t)
	newModule(t, root, "lib/libx", "")
	newModule(t, root, "lib/liby", "")
	newModule(t, root, "testing/libytest", "")
	newModule(t, root, "cmd/foo", "")
	newModule(t, root, "tools/release", "")
	writeFile(t, root, "cmd/bare/main.go", "package main\n")

	tests := []struct {
		rel         string
		outline     readme.Outline
		pkg         string
		testHelpers bool
	}{
		{rel: "lib/libx", outline: readme.Library, pkg: "libx"},
		{rel: "lib/liby", outline: readme.Library, pkg: "liby", testHelpers: true},
		{rel: "testing/libytest", outline: readme.Library, pkg: "libytest"},
		{rel: "cmd/foo", outline: readme.Command, pkg: "foo"},
		{rel: "cmd/bare", outline: readme.Command, pkg: "bare"},
		{rel: "tools/release", outline: readme.None, pkg: "release"},
	}

	for _, tt := range tests {
		t.Run(tt.rel, func(t *testing.T) {
			p, err := readme.Locate(filepath.Join(root, tt.rel))
			require.NoError(t, err)

			assert.Equal(t, root, p.Root)
			assert.Equal(t, tt.rel, p.Rel)
			assert.Equal(t, tt.outline, p.Outline)
			assert.Equal(t, tt.pkg, p.Package)
			assert.Equal(t, tt.testHelpers, p.TestHelpers)
		})
	}
}

func TestLocateNoModule(t *testing.T) {
	root := newRepo(t)
	writeFile(t, root, "docs/auth.md", "# Auth\n")

	_, err := readme.Locate(filepath.Join(root, "docs"))
	require.ErrorIs(t, err, readme.ErrNoModule)
	assert.ErrorContains(t, err, "docs has no go.mod")
}

func TestLocateNoRepository(t *testing.T) {
	_, err := readme.Locate(t.TempDir())
	require.ErrorIs(t, err, readme.ErrNoRepository)
}
