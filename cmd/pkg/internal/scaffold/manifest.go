package scaffold

import "slices"

// entry is one path a scaffold may hold: a file rendered from a template, or a symbolic link.
type entry struct {
	// Template is the file's path under templates/, or empty for a link.
	Template string
	// Output is the path in the target directory, slash-separated.
	Output string
	// Link is the target of the symbolic link at Output, when Template is empty.
	Link string
	// Variants and Layouts are those that get the entry; nil means all of them.
	Variants []Variant
	Layouts  []Layout
}

// Includes reports whether a scaffold of the variant and layout gets the entry.
func (e entry) Includes(v Variant, l Layout) bool {
	return (e.Variants == nil || slices.Contains(e.Variants, v)) && (e.Layouts == nil || slices.Contains(e.Layouts, l))
}

// agentsFile is the agent instructions file, which CLAUDE.md links to.
const agentsFile = "AGENTS.md"

// manifest maps every template to its output path and the variants and layouts that get it, in the order a scaffold is
// written: the project's files, then its Go code.
func manifest() []entry {
	return append(projectEntries(), codeEntries()...)
}

// projectEntries are the files around a scaffold's code. A unit gets no repository-wide file: the monorepo's root holds
// them already, and the report lists the lines a unit adds to them.
func projectEntries() []entry {
	http := []Variant{HTTPService}
	cli := []Variant{CLITool}
	standalone := []Layout{Standalone}
	unit := []Layout{Unit}

	return []entry{
		{Template: "go-version.tmpl", Output: ".go-version", Layouts: standalone},
		{Template: "go.mod.tmpl", Output: "go.mod"},
		{Template: "mise.toml.tmpl", Output: "mise.toml", Layouts: standalone},
		{Template: "http-service/AGENTS.md.tmpl", Output: agentsFile, Variants: http, Layouts: standalone},
		{Template: "cli-tool/AGENTS.md.tmpl", Output: agentsFile, Variants: cli, Layouts: standalone},
		{Output: "CLAUDE.md", Link: agentsFile, Layouts: standalone},
		{Template: "editorconfig.tmpl", Output: ".editorconfig", Layouts: standalone},
		{Template: "gitattributes.tmpl", Output: ".gitattributes", Layouts: standalone},
		{Template: "gitignore.tmpl", Output: ".gitignore", Layouts: standalone},
		{Template: "dockerignore.tmpl", Output: ".dockerignore"},
		{Template: "make/common.mk.tmpl", Output: "make/common.mk", Layouts: standalone},
		{Template: "make/service.mk.tmpl", Output: "make/service.mk", Layouts: standalone},
		{Template: "github/workflows/ci.yaml.tmpl", Output: ".github/workflows/ci.yaml", Layouts: standalone},
		{
			Template: "github/workflows/pr-title.yaml.tmpl",
			Output:   ".github/workflows/pr-title.yaml",
			Layouts:  standalone,
		},
		{
			Template: "github/workflows/vulncheck.yaml.tmpl",
			Output:   ".github/workflows/vulncheck.yaml",
			Layouts:  standalone,
		},
		{Template: "github/dependabot.yaml.tmpl", Output: ".github/dependabot.yaml", Layouts: standalone},
		{Template: "github/actionlint.yaml.tmpl", Output: ".github/actionlint.yaml", Layouts: standalone},
		{Template: "http-service/envrc.example.tmpl", Output: ".envrc.example", Variants: http},
		{Template: "cli-tool/envrc.example.tmpl", Output: ".envrc.example", Variants: cli},
		{Template: "Makefile.tmpl", Output: "Makefile", Layouts: standalone},
		{Template: "unit/Makefile.tmpl", Output: "Makefile", Layouts: unit},
		{Template: "http-service/Dockerfile.tmpl", Output: "Dockerfile", Variants: http},
		{Template: "cli-tool/Dockerfile.tmpl", Output: "Dockerfile", Variants: cli},
		{Template: "http-service/README.md.tmpl", Output: "README.md", Variants: http},
		{Template: "cli-tool/README.md.tmpl", Output: "README.md", Variants: cli},
		{Template: "golangci.yml.tmpl", Output: ".golangci.yml", Layouts: standalone},
	}
}

// codeEntries are a scaffold's Go code.
func codeEntries() []entry {
	http := []Variant{HTTPService}
	cli := []Variant{CLITool}

	return []entry{
		{Template: "main.go.tmpl", Output: "main.go"},
		{Template: "http-service/cmd/root.go.tmpl", Output: "cmd/root.go", Variants: http},
		{Template: "http-service/cmd/serve.go.tmpl", Output: "cmd/serve.go", Variants: http},
		{Template: "http-service/cmd/export_test.go.tmpl", Output: "cmd/export_test.go", Variants: http},
		{Template: "http-service/cmd/serve_test.go.tmpl", Output: "cmd/serve_test.go", Variants: http},
		{Template: "cli-tool/cmd/root.go.tmpl", Output: "cmd/root.go", Variants: cli},
		{Template: "cli-tool/cmd/hello.go.tmpl", Output: "cmd/hello.go", Variants: cli},
		{Template: "cli-tool/cmd/export_test.go.tmpl", Output: "cmd/export_test.go", Variants: cli},
		{Template: "cli-tool/cmd/hello_test.go.tmpl", Output: "cmd/hello_test.go", Variants: cli},
		{Template: "http-service/internal/app/app.go.tmpl", Output: "internal/app/app.go", Variants: http},
		{Template: "cli-tool/internal/app/app.go.tmpl", Output: "internal/app/app.go", Variants: cli},
		{Template: "http-service/internal/config/config.go.tmpl", Output: "internal/config/config.go", Variants: http},
		{Template: "http-service/internal/config/errors.go.tmpl", Output: "internal/config/errors.go", Variants: http},
		{
			Template: "http-service/internal/config/defaults.go.tmpl",
			Output:   "internal/config/defaults.go",
			Variants: http,
		},
		{Template: "http-service/internal/config/module.go.tmpl", Output: "internal/config/module.go", Variants: http},
		{
			Template: "http-service/internal/config/configtest/configtest.go.tmpl",
			Output:   "internal/config/configtest/configtest.go",
			Variants: http,
		},
		{
			Template: "http-service/internal/config/config_test.go.tmpl",
			Output:   "internal/config/config_test.go",
			Variants: http,
		},
		{Template: "http-service/internal/public/module.go.tmpl", Output: "internal/public/module.go", Variants: http},
		{
			Template: "http-service/internal/public/config_test.go.tmpl",
			Output:   "internal/public/config_test.go",
			Variants: http,
		},
		{
			Template: "http-service/internal/public/module_test.go.tmpl",
			Output:   "internal/public/module_test.go",
			Variants: http,
		},
		{
			Template: "http-service/internal/private/module.go.tmpl",
			Output:   "internal/private/module.go",
			Variants: http,
		},
		{
			Template: "http-service/internal/private/module_test.go.tmpl",
			Output:   "internal/private/module_test.go",
			Variants: http,
		},
		{Template: "internal/greeting/greeting.go.tmpl", Output: "internal/greeting/greeting.go"},
		{Template: "internal/greeting/module.go.tmpl", Output: "internal/greeting/module.go"},
		{Template: "internal/greeting/greeting_test.go.tmpl", Output: "internal/greeting/greeting_test.go"},
		{Template: "http-service/internal/hello/handler.go.tmpl", Output: "internal/hello/handler.go", Variants: http},
		{Template: "http-service/internal/hello/module.go.tmpl", Output: "internal/hello/module.go", Variants: http},
		{
			Template: "http-service/internal/hello/handler_test.go.tmpl",
			Output:   "internal/hello/handler_test.go",
			Variants: http,
		},
		{Template: "cli-tool/internal/hello/runner.go.tmpl", Output: "internal/hello/runner.go", Variants: cli},
		{Template: "cli-tool/internal/hello/module.go.tmpl", Output: "internal/hello/module.go", Variants: cli},
		{
			Template: "cli-tool/internal/hello/export_test.go.tmpl",
			Output:   "internal/hello/export_test.go",
			Variants: cli,
		},
		{
			Template: "cli-tool/internal/hello/runner_test.go.tmpl",
			Output:   "internal/hello/runner_test.go",
			Variants: cli,
		},
	}
}
