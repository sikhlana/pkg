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

func TestToolsPrintsEveryGoBuiltPin(t *testing.T) {
	f := fixture.New(t)
	f.Write(
		"mise.toml",
		"[tools]\nbuf = \"1.75.0\"\n\"go:go.uber.org/mock/mockgen\" = \"v0.6.0\"\nshellcheck = \"0.12.0\"\n",
	)
	f.Commit("Pin tools")

	goBinary, err := os.Executable()
	require.NoError(t, err)

	// A stand-in for mise which: the test binary for Go-built tools, an executable without Go's build info for
	// shellcheck.
	bin := t.TempDir()
	script := fixture.NotGoExecutable(t)
	require.NoError(t, os.WriteFile(filepath.Join(bin, "mise"), []byte("#!/bin/sh\n"+
		"case \"$2\" in shellcheck) echo '"+script+"' ;; *) echo '"+goBinary+"' ;; esac\n"), 0o700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Chdir(f.Root)

	var out bytes.Buffer

	root := cmd.Root()
	root.SetOut(&out)
	root.SetArgs([]string{"tools"})

	require.NoError(t, root.ExecuteContext(t.Context()))
	assert.Equal(t, "buf="+goBinary+"\nmockgen="+goBinary+"\n", out.String())
}

func TestToolsWithoutMiseFile(t *testing.T) {
	t.Chdir(fixture.New(t).Root)

	root := cmd.Root()
	root.SetArgs([]string{"tools"})

	require.ErrorContains(t, root.ExecuteContext(t.Context()), "reading mise.toml")
}
