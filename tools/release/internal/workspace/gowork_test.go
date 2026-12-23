package workspace_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/tools/release/internal/fixture"
	"go.saifmahmud.name/pkg/tools/release/internal/workspace"
)

func TestWriteGoWorkListsEveryModuleDirectory(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("cache/go.mod", "module "+fixture.ModulePrefix+"/cache\n\ngo 1.27\n")
	f.Write("logger/testdata/mod/go.mod", "module example.com/fixture\n")
	f.Write("_scratch/go.mod", "module example.com/scratch\n")
	f.Write(".hidden/go.mod", "module example.com/hidden\n")

	changed, err := workspace.WriteGoWork(f.Root)
	require.NoError(t, err)

	assert.True(t, changed)
	assert.Equal(t, "go 1.27\n\nuse (\n\t./cache\n\t./logger\n)\n", readGoWork(t, f))
}

func TestWriteGoWorkLeavesToolingOut(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Use("tools/release")

	_, err := workspace.WriteGoWork(f.Root)
	require.NoError(t, err)

	assert.Equal(t, "go 1.27\n\nuse (\n\t./logger\n)\n", readGoWork(t, f))
}

func TestWriteGoWorkTakesTheGoVersionFile(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write(".go-version", "1.28\n")

	_, err := workspace.WriteGoWork(f.Root)
	require.NoError(t, err)

	assert.Equal(t, "go 1.28\n\nuse (\n\t./logger\n)\n", readGoWork(t, f))
}

// A module at a patch release a dependency forces raises go.work's go line to it, or the go command refuses the
// workspace; a module at another language version, which the invariants report, doesn't.
func TestWriteGoWorkTakesTheHighestPatchRelease(t *testing.T) {
	for name, tc := range map[string]struct {
		loggerGo string
		want     string
	}{
		"patch release":    {loggerGo: "1.27.1", want: "go 1.27.1\n"},
		"language version": {loggerGo: "1.27", want: "go 1.27\n"},
		"zero patch":       {loggerGo: "1.27.0", want: "go 1.27.0\n"},
		"other language":   {loggerGo: "1.28", want: "go 1.27\n"},
	} {
		t.Run(name, func(t *testing.T) {
			f := fixture.New(t)
			f.AddModule("logger", "0.1.0")
			f.AddModule("metrics", "0.1.0")
			f.Write("logger/go.mod", "module "+fixture.ModulePrefix+"/logger\n\ngo "+tc.loggerGo+"\n")

			_, err := workspace.WriteGoWork(f.Root)
			require.NoError(t, err)

			assert.Equal(t, tc.want+"\nuse (\n\t./logger\n\t./metrics\n)\n", readGoWork(t, f))
		})
	}
}

// The go command loads a workspace whose module needs a patch release, which a go line at the language version fails.
func TestWriteGoWorkLoadsWithAPatchReleaseModule(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("logger/go.mod", "module "+fixture.ModulePrefix+"/logger\n\ngo 1.27.1\n")

	_, err := workspace.WriteGoWork(f.Root)
	require.NoError(t, err)

	cmd := exec.CommandContext(t.Context(), "go", "list", "-m")
	cmd.Dir = f.Root
	cmd.Env = append(os.Environ(), "GOWORK="+filepath.Join(f.Root, "go.work"), "GOTOOLCHAIN=local", "GOFLAGS=")

	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "go list -m: %s", out)
	assert.Equal(t, fixture.ModulePrefix+"/logger\n", string(out))
}

func TestWriteGoWorkDropsOtherDirectives(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("go.work", "go 1.27\n\ntoolchain go1.27.3\n\ngodebug default=go1.26\n\nuse ./logger\n\n"+
		"replace example.com/x => ./x\n")

	changed, err := workspace.WriteGoWork(f.Root)
	require.NoError(t, err)

	assert.True(t, changed)
	assert.Equal(t, "go 1.27\n\nuse (\n\t./logger\n)\n", readGoWork(t, f))
}

func TestWriteGoWorkLeavesAnUpToDateFileAlone(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("go.work", "go 1.27\n\nuse (\n\t./logger\n)\n")

	p := filepath.Join(f.Root, "go.work")
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	require.NoError(t, os.Chtimes(p, old, old))

	changed, err := workspace.WriteGoWork(f.Root)
	require.NoError(t, err)

	assert.False(t, changed)
	assert.Equal(t, "go 1.27\n\nuse (\n\t./logger\n)\n", readGoWork(t, f))

	info, err := os.Stat(p)
	require.NoError(t, err)
	assert.True(t, info.ModTime().Equal(old), "go.work was rewritten")
}

func TestWriteGoWorkRegeneratesABrokenFile(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Write("go.work", "go 1.27\n\nuse (\n<<<<<<< HEAD\n\t./logger\n=======\n")

	changed, err := workspace.WriteGoWork(f.Root)
	require.NoError(t, err)

	assert.True(t, changed)
	assert.Equal(t, "go 1.27\n\nuse (\n\t./logger\n)\n", readGoWork(t, f))
}

func TestWriteGoWorkWithoutAGoWork(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Remove("go.work")

	changed, err := workspace.WriteGoWork(f.Root)
	require.NoError(t, err)

	assert.True(t, changed)
	assert.Equal(t, "go 1.27\n\nuse (\n\t./logger\n)\n", readGoWork(t, f))
}

// The committed go.work's layout: nested and top-level modules, sorted by path, one tab-indented entry per line.
func TestWriteGoWorkMatchesTheCommittedLayout(t *testing.T) {
	f := fixture.New(t)

	for _, dir := range []string{"url/urlmask", "amqp/amqpclient", "broadcast", "http/httpclient", "amqp/amqpqueue"} {
		f.AddModule(dir, "0.1.0")
	}

	f.Write("go.work", "go 1.27\n")

	_, err := workspace.WriteGoWork(f.Root)
	require.NoError(t, err)

	assert.Equal(t, `go 1.27

use (
	./amqp/amqpclient
	./amqp/amqpqueue
	./broadcast
	./http/httpclient
	./url/urlmask
)
`, readGoWork(t, f))
}

func TestWriteGoWorkPassesTheInvariants(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.AddModule("http/server", "0.1.0")
	f.Unuse("logger")
	f.Use("old")
	f.Write(".go-version", "1.27\n")
	f.Write("go.work", "go 1.26\n\nuse (\n\t./http/server\n\t./old\n\t./tools/release\n)\n")

	_, err := workspace.WriteGoWork(f.Root)
	require.NoError(t, err)

	assert.Empty(t, load(t, f).Check(nil))
}

func TestWriteGoWorkWithoutAGoVersionFile(t *testing.T) {
	f := fixture.New(t)
	f.Remove(".go-version")

	_, err := workspace.WriteGoWork(f.Root)
	require.ErrorContains(t, err, "reading .go-version")
}

func readGoWork(t *testing.T, f fixture.Repo) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(f.Root, "go.work"))
	require.NoError(t, err)

	return string(data)
}
