package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/tools/release/fixture"
)

func TestGoworkWritesGoWork(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("cache/go.mod", "module "+fixture.ModulePrefix+"/cache\n\ngo 1.27\n")
	t.Chdir(filepath.Join(f.Root, "logger"))

	root := newRootCommand()
	root.SetArgs([]string{"gowork"})

	require.NoError(t, root.ExecuteContext(t.Context()))

	data, err := os.ReadFile(filepath.Join(f.Root, "go.work"))
	require.NoError(t, err)
	assert.Equal(t, "go 1.27\n\nuse (\n\t./cache\n\t./logger\n)\n", string(data))
}
