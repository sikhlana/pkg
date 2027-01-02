package cmd_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cmd/release/internal/cmd"
	"go.saifmahmud.name/pkg/cmd/release/internal/fixture"
)

func TestGoworkRepairsAGoWorkThatDoesntParse(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("cache/go.mod", "module "+fixture.ModulePrefix+"/cache\n\ngo 1.27\n")
	f.Write("go.work", "go 1.27\n\nuse (\n")
	t.Chdir(filepath.Join(f.Root, "logger"))

	var out bytes.Buffer

	root := cmd.Root()
	root.SetOut(&out)
	root.SetArgs([]string{"gowork"})

	require.NoError(t, root.ExecuteContext(t.Context()))
	assert.Equal(t, "wrote go.work\n", out.String())

	data, err := os.ReadFile(filepath.Join(f.Root, "go.work"))
	require.NoError(t, err)
	assert.Equal(t, "go 1.27\n\nuse (\n\t./cache\n\t./logger\n)\n", string(data))
}

// gowork never names a module, so it works in a repository that doesn't declare its path yet.
func TestGoworkRunsWithoutAModulePath(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("go.work", "go 1.27\n")
	f.Remove(".module-path")
	t.Chdir(f.Root)

	var out bytes.Buffer

	root := cmd.Root()
	root.SetOut(&out)
	root.SetArgs([]string{"gowork"})
	require.NoError(t, root.ExecuteContext(t.Context()))

	assert.Equal(t, "wrote go.work\n", out.String())
}
