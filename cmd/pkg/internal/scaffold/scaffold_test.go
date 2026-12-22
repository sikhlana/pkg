package scaffold_test

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/scaffold"
)

func TestWriteHTTPService(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "billing-api")

	plan, result := write(t, scaffold.Options{
		Type:   "http-service",
		Layout: "standalone",
		Name:   "billing-api",
		Module: "github.com/acme/billing-api",
		Dir:    dir,
	}, t.TempDir())

	assert.Equal(t, "BILLING_API", plan.Env)
	assert.Empty(t, result.Skipped)
	assert.Contains(t, result.Written, "internal/public/module.go")
	assert.Equal(t, "module github.com/acme/billing-api\n\ngo 1.27\n", read(t, dir, "go.mod"))
	assert.Contains(t, read(t, dir, ".envrc.example"), `export BILLING_API_PUBLIC_PORT="8080"`)
	assert.Contains(t, read(t, dir, "internal/config/config_test.go"), `"BILLING_API_PUBLIC_PORT"`)
	assert.Contains(t, read(t, dir, "internal/app/app.go"), `const Name = "billing-api"`)
	assert.Equal(t, "1.27\n", read(t, dir, ".go-version"))
	assert.Contains(t, read(t, dir, "mise.toml"), `golangci-lint = "2.15.0"`)
	assert.Contains(t, read(t, dir, "mise.toml"), `modernize" = "v0.53.0"`)

	link, err := os.Readlink(filepath.Join(dir, "CLAUDE.md"))
	require.NoError(t, err)
	assert.Equal(t, "AGENTS.md", link)

	assertNoPlaceholders(t, dir)
}

func TestWriteCLITool(t *testing.T) {
	dir := t.TempDir()

	_, result := write(t, scaffold.Options{
		Type:   "cli-tool",
		Layout: "standalone",
		Name:   "demo",
		Module: "example.com/demo",
		Dir:    dir,
	}, t.TempDir())

	assert.Contains(t, result.Written, "main.go")
	assert.Contains(t, result.Written, "cmd/hello.go")
	assert.Contains(t, result.Written, "internal/hello/runner.go")

	for _, p := range result.Written {
		assert.NotContains(t, p, "public", "no server package")
		assert.NotContains(t, p, "private", "no server package")
		assert.NotContains(t, p, "serve", "no serve command")

		if strings.HasSuffix(p, ".go") {
			assert.NotContains(t, read(t, dir, p), "httphealth", "%s uses no health probes", p)
			assert.NotContains(t, read(t, dir, p), "httpserver", "%s uses no HTTP server", p)
		}
	}

	assert.NotContains(t, read(t, dir, "Dockerfile"), "EXPOSE")
	assert.NotContains(t, read(t, dir, "AGENTS.md"), "internal/config")
	assertNoPlaceholders(t, dir)
}

func TestWriteUnitOnlyInsideItsDirectory(t *testing.T) {
	root := gitRepo(t)

	for file, content := range map[string]string{
		".gitignore":     "/bin/\n",
		".gitattributes": "* text=auto eol=lf\n",
		"go.work":        "go 1.27\n",
		".golangci.yml":  "version: \"2\"\n",
	} {
		writeFile(t, root, file, content)
	}

	before := snapshot(t, root)

	plan, result := write(t, scaffold.Options{
		Type:   "http-service",
		Layout: "unit",
		Name:   "billing-api",
		Module: "github.com/acme/mono/services/billing-api",
	}, root)

	assert.Equal(t, filepath.Join(root, "services", "billing-api"), plan.Dir)
	assert.Equal(t, "services/billing-api", plan.UnitDir)
	assert.NotContains(t, result.Written, ".gitignore")
	assert.NotContains(t, result.Written, "mise.toml")
	assert.NotContains(t, result.Written, ".github/workflows/ci.yaml")
	assert.Contains(t, result.Written, ".dockerignore")

	after := snapshot(t, root)

	for path, sum := range after {
		if strings.HasPrefix(path, "services/billing-api/") {
			delete(after, path)

			continue
		}

		assert.Equal(t, before[path], sum, "%s is unchanged", path)
	}

	assert.Equal(t, before, after, "nothing outside the unit changed")

	additions := map[string]scaffold.RootAddition{}

	for _, a := range plan.Report(result).RootAdditions {
		additions[a.File] = a
	}

	assert.Equal(t, []string{"/services/billing-api/billing-api"}, additions[".gitignore"].Lines)
	assert.Equal(t, []string{"mock_*_test.go linguist-generated=true"}, additions[".gitattributes"].Lines)
	assert.Equal(t, "go work use ./services/billing-api", additions["go.work"].Command)
	assert.Equal(t, []string{"github.com/acme/mono/services/billing-api"}, additions[".golangci.yml"].Lines)
}

func TestWriteUnitPlace(t *testing.T) {
	tests := []struct {
		dir     string
		unitDir string
		include string
	}{
		{dir: "apps/billing-api", unitDir: "apps/billing-api", include: "include ../../make/common.mk\n"},
		{dir: "apps/team/billing", unitDir: "apps/team/billing", include: "include ../../../make/service.mk\n"},
		{dir: "billing", unitDir: "billing", include: "include ../make/common.mk\n"},
	}

	for _, tt := range tests {
		t.Run(tt.dir, func(t *testing.T) {
			root := gitRepo(t)

			plan, result := write(t, scaffold.Options{
				Type:   "cli-tool",
				Layout: "unit",
				Name:   "billing-api",
				Module: "example.com/mono/billing-api",
				Dir:    tt.dir,
			}, root)

			assert.Equal(t, tt.unitDir, plan.UnitDir)
			assert.Contains(t, read(t, plan.Dir, "Makefile"), tt.include)

			additions := plan.Report(result).RootAdditions
			require.Len(t, additions, 4)
			assert.Equal(t, []string{"/" + tt.unitDir + "/billing-api"}, additions[0].Lines)
			assert.Equal(t, "go work init ./"+tt.unitDir, additions[2].Command, "the repository has no go.work")
		})
	}
}

func TestUnitNeedsRepository(t *testing.T) {
	cwd := t.TempDir()

	_, err := scaffold.NewPlan(t.Context(), scaffold.Options{
		Type:   "http-service",
		Layout: "unit",
		Name:   "billing-api",
		Module: "example.com/billing-api",
	}, cwd)
	require.ErrorIs(t, err, scaffold.ErrNoRepository)
	require.ErrorContains(t, err, "a unit needs a git repository")

	entries, err := os.ReadDir(cwd)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestUnitOutsideRepository(t *testing.T) {
	root := gitRepo(t)

	for _, dir := range []string{".", "..", filepath.Join(t.TempDir(), "elsewhere")} {
		_, err := scaffold.NewPlan(t.Context(), scaffold.Options{
			Type:   "http-service",
			Layout: "unit",
			Name:   "billing-api",
			Module: "example.com/billing-api",
			Dir:    dir,
		}, root)
		require.ErrorIs(t, err, scaffold.ErrOutsideRepository, dir)
	}
}

func TestNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "AGENTS.md", "# Mine\n")

	o := scaffold.Options{Type: "http-service", Layout: "standalone", Name: "svc", Module: "example.com/svc", Dir: dir}

	_, first := write(t, o, t.TempDir())

	assert.Equal(t, []string{"AGENTS.md"}, first.Skipped)
	assert.Equal(t, "# Mine\n", read(t, dir, "AGENTS.md"))
	assert.Contains(t, first.Written, "go.mod")
	assert.Contains(t, first.Written, "CLAUDE.md")

	before := snapshot(t, dir)

	_, second := write(t, o, t.TempDir())

	assert.Empty(t, second.Written)
	assert.ElementsMatch(t, append(first.Written, first.Skipped...), second.Skipped)
	assert.Equal(t, before, snapshot(t, dir), "no file changed")
}

func TestRefusesInvalidInputs(t *testing.T) {
	valid := scaffold.Options{Type: "http-service", Layout: "standalone", Name: "svc", Module: "example.com/svc"}

	tests := []struct {
		name    string
		edit    func(*scaffold.Options)
		want    error
		message string
	}{
		{
			name:    "uppercase name",
			edit:    func(o *scaffold.Options) { o.Name = "BillingAPI" },
			want:    scaffold.ErrInvalidName,
			message: `invalid name "BillingAPI"`,
		},
		{name: "empty name", edit: func(o *scaffold.Options) { o.Name = "" }, want: scaffold.ErrInvalidName},
		{
			name:    "name starting with a digit",
			edit:    func(o *scaffold.Options) { o.Name = "2fa-api" },
			want:    scaffold.ErrInvalidName,
			message: `invalid name "2fa-api": start with a lowercase letter`,
		},
		{
			name:    "name ending with a hyphen",
			edit:    func(o *scaffold.Options) { o.Name = "api-" },
			want:    scaffold.ErrInvalidName,
			message: `invalid name "api-"`,
		},
		{
			name:    "name starting with a hyphen",
			edit:    func(o *scaffold.Options) { o.Name = "-api" },
			want:    scaffold.ErrInvalidName,
			message: `invalid name "-api"`,
		},
		{
			name:    "module path with a space",
			edit:    func(o *scaffold.Options) { o.Module = "example.com/billing api" },
			want:    scaffold.ErrInvalidModule,
			message: `invalid module path "example.com/billing api"`,
		},
		{
			name:    "unknown type",
			edit:    func(o *scaffold.Options) { o.Type = "worker" },
			want:    scaffold.ErrUnknownType,
			message: `unknown type "worker"`,
		},
		{
			name:    "unknown layout",
			edit:    func(o *scaffold.Options) { o.Layout = "mono" },
			want:    scaffold.ErrUnknownLayout,
			message: `unknown layout "mono"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "target")
			o := valid
			o.Dir = dir
			tt.edit(&o)

			_, err := scaffold.NewPlan(t.Context(), o, t.TempDir())
			require.ErrorIs(t, err, tt.want)
			require.ErrorContains(t, err, tt.message)
			assert.NoDirExists(t, dir, "nothing is written")
		})
	}
}

func TestAcceptsNames(t *testing.T) {
	for _, name := range []string{"a", "svc", "billing-api", "api2", "a-1", "x--y"} {
		_, err := scaffold.NewPlan(t.Context(), scaffold.Options{
			Type:   "cli-tool",
			Layout: "standalone",
			Name:   name,
			Module: "example.com/" + name,
		}, t.TempDir())
		require.NoError(t, err, name)
	}
}

func TestBinaryName(t *testing.T) {
	tests := []struct {
		module string
		binary string
	}{
		{module: "github.com/acme/billing-api", binary: "billing-api"},
		{module: "github.com/acme/billing", binary: "billing"},
		{module: "github.com/acme/billing/v2", binary: "billing"},
		{module: "example.com/v2", binary: "example.com"},
	}

	for _, tt := range tests {
		t.Run(tt.module, func(t *testing.T) {
			plan, err := scaffold.NewPlan(t.Context(), scaffold.Options{
				Type:   "http-service",
				Layout: "standalone",
				Name:   "billing-api",
				Module: tt.module,
			}, t.TempDir())
			require.NoError(t, err)
			assert.Equal(t, tt.binary, plan.Binary)
		})
	}
}

func TestBinaryIgnoredByModulePath(t *testing.T) {
	dir := t.TempDir()

	plan, result := write(t, scaffold.Options{
		Type:   "http-service",
		Layout: "standalone",
		Name:   "billing-api",
		Module: "github.com/acme/billing",
		Dir:    dir,
	}, t.TempDir())

	assert.True(t, strings.HasSuffix(read(t, dir, ".gitignore"), "\n/billing\n"))

	report := plan.Report(result)
	assert.Equal(t, "billing", report.Binary)
	require.NotEmpty(t, report.Notes)
	assert.Contains(t, report.Notes[0], "The binary is billing, not billing-api")
}

func TestDescription(t *testing.T) {
	dir := t.TempDir()

	write(t, scaffold.Options{
		Type:        "http-service",
		Layout:      "standalone",
		Name:        "svc",
		Module:      "example.com/svc",
		Dir:         dir,
		Description: `Bills "customers"` + "\nmonthly.",
	}, t.TempDir())

	assert.Contains(t, read(t, dir, "README.md"), "\nBills \"customers\" monthly.\n")
	assert.Contains(t, read(t, dir, "AGENTS.md"), "\nBills \"customers\" monthly.\n")
	assert.Contains(t, read(t, dir, "main.go"), "// Command svc Bills \"customers\" monthly.\n")
	assert.Contains(t, read(t, dir, "cmd/root.go"), `k.RootCommand(app.Name, "Bills \"customers\" monthly")`)
	assert.NotContains(t, read(t, dir, "README.md"), "TODO")
}

// write plans and writes a scaffold from o in cwd, failing the test on any error.
func write(t *testing.T, o scaffold.Options, cwd string) (scaffold.Plan, scaffold.Result) {
	t.Helper()

	plan, err := scaffold.NewPlan(t.Context(), o, cwd)
	require.NoError(t, err)

	result, err := plan.Write()
	require.NoError(t, err)

	return plan, result
}

// gitRepo returns the root of a new git repository, with symbolic links in its path resolved as git resolves them.
func gitRepo(t *testing.T) string {
	t.Helper()

	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	out, err := exec.CommandContext(t.Context(), "git", "init", "-q", root).CombinedOutput()
	require.NoError(t, err, string(out))

	return root
}

// snapshot returns each file's content hash under root, by its slash-separated path, .git left out.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()

	sums := map[string]string{}

	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}

			return err
		}

		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}

		data, err := os.ReadFile(p)
		if err != nil {
			link, linkErr := os.Readlink(p)
			if linkErr != nil {
				return err
			}

			data = []byte("-> " + link)
		}

		sum := sha256.Sum256(data)
		sums[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])

		return nil
	})
	require.NoError(t, err)

	return sums
}

func assertNoPlaceholders(t *testing.T, dir string) {
	t.Helper()

	for path := range snapshot(t, dir) {
		assert.NotRegexp(t, `\{\{[A-Z_]+\}\}`, read(t, dir, path), "%s has every placeholder filled", path)
	}
}

func read(t *testing.T, dir, rel string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	require.NoError(t, err)

	return string(data)
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()

	path := filepath.Join(root, rel)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}
