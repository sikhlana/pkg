package scaffold

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/baked"
)

// repoPath prefixes every module of this repository.
const repoPath = "go.saifmahmud.name/pkg/"

// Report is what pkg new did and what's left to do. Its JSON field names are a contract with every installed copy of
// the skill: a release may add fields, never rename or drop one.
type Report struct {
	// Type and Layout are the variant and layout written.
	Type   Variant `json:"type"`
	Layout Layout  `json:"layout"`
	// Dir is the target directory, absolute.
	Dir string `json:"dir"`
	// Root is the repository root for a unit, and empty for a standalone scaffold.
	Root string `json:"root"`
	// Name, Module and Binary are the project's name, module path and the binary go build . names.
	Name   string `json:"name"`
	Module string `json:"module"`
	Binary string `json:"binary"`
	// Written and Skipped are paths relative to Dir: those written, and those left as they were because they existed,
	// for the agent to merge the scaffold's lines into.
	Written []string `json:"written"`
	Skipped []string `json:"skipped"`
	// RootAdditions are the lines a unit adds to the repository's root files; empty for a standalone scaffold.
	RootAdditions []RootAddition `json:"root_additions"`
	// Notes are things to know before running the steps.
	Notes []string `json:"notes"`
	// Steps are the commands that finish the scaffold, in order.
	Steps []Step `json:"steps"`
}

// RootAddition is what a unit needs in one of the repository's root files.
type RootAddition struct {
	// File is the root file's path from the repository root.
	File string `json:"file"`
	// Lines are the lines the file needs, unless it holds them already.
	Lines []string `json:"lines"`
	// Command applies the addition when the repository has no convention of its own for it, or is empty.
	Command string `json:"command"`
	// Note says how to apply it.
	Note string `json:"note"`
}

// Step is one stage of finishing a scaffold.
type Step struct {
	// Name identifies the step: tools, fetch, generate, fix, lint, test, scan, smoke, tidy or report.
	Name string `json:"name"`
	// Dir is where its commands run.
	Dir string `json:"dir"`
	// Commands run in order, in a POSIX shell.
	Commands []string `json:"commands"`
	// Note says what passing looks like and what to watch for.
	Note string `json:"note"`
}

// Report returns the report for writing p with result r.
func (p Plan) Report(r Result) Report {
	return Report{
		Type:          p.Variant,
		Layout:        p.Layout,
		Dir:           p.Dir,
		Root:          p.Root,
		Name:          p.Name,
		Module:        p.Module,
		Binary:        p.Binary,
		Written:       nonNil(r.Written),
		Skipped:       nonNil(r.Skipped),
		RootAdditions: p.rootAdditions(),
		Notes:         p.notes(r),
		Steps:         p.steps(),
	}
}

func (p Plan) rootAdditions() []RootAddition {
	if p.Layout != Unit {
		return []RootAddition{}
	}

	work := RootAddition{
		File:    "go.work",
		Lines:   []string{"./" + p.UnitDir},
		Command: "go work use ./" + p.UnitDir,
		Note: "Register the unit with the repository's own target for go.work if it has one, which keeps the use list " +
			"ordered and complete; otherwise run the command from the repository root.",
	}

	if _, err := os.Stat(filepath.Join(p.Root, "go.work")); err != nil {
		work.Command = "go work init ./" + p.UnitDir
		work.Note = "The repository has no go.work yet: run the command from the repository root, unless it has its " +
			"own target for go.work."
	}

	return []RootAddition{
		{
			File:  ".gitignore",
			Lines: []string{"/" + p.UnitDir + "/" + p.Binary},
			Note:  "The binary go build . leaves in the unit's directory.",
		},
		{
			File:  ".gitattributes",
			Lines: []string{"mock_*_test.go linguist-generated=true"},
			Note:  "mockgen's output, collapsed in diffs.",
		},
		work,
		{
			File:  ".golangci.yml",
			Lines: []string{p.Module},
			Note:  "An entry of formatters.settings.goimports.local-prefixes, unless one already covers the module path.",
		},
	}
}

func (p Plan) notes(r Result) []string {
	notes := []string{}

	if p.Binary != p.Name {
		notes = append(notes, fmt.Sprintf("The binary is %s, not %s: go build . names it after the module path's last "+
			"element, and the scaffold's ignore lines name %s.", p.Binary, p.Name, p.Binary))
	}

	if len(r.Skipped) > 0 {
		notes = append(notes, "Skipped files already existed and are unchanged: merge the scaffold's lines into each "+
			"rather than replacing it.")
	}

	if p.Layout == Unit {
		notes = append(notes, "Apply the root additions, following the repository's own conventions, before the steps.")
	}

	return append(notes,
		"Run make through direnv (direnv exec . make <target>) once the project has an .envrc.",
		"If a template no longer compiles against a newer module release, read that module's recipe with pkg docs "+
			"<module>, fix the scaffold, and tell the user which template drifted.",
	)
}

// steps returns Step 5's commands for p's variant and layout, then Step 6's report.
func (p Plan) steps() []Step {
	toolsDir := p.Dir

	if p.Layout == Unit {
		toolsDir = p.Root
	}

	test := "Offline. Confirm the tests ran (go test -v shows each), not just compiled."

	if p.Variant == HTTPService {
		test += " make test includes the drain test, which waits out the 5s drain delay."
	}

	return []Step{
		{
			Name:     "tools",
			Dir:      toolsDir,
			Commands: []string{"mise install"},
			Note: "Installs Go from .go-version, then golangci-lint and modernize from mise.toml. Never run mise trust " +
				"(or mise install -y on an untrusted config) or direnv allow yourself: if mise reports mise.toml " +
				"untrusted, tell the user and stop.",
		},
		{
			Name:     "fetch",
			Dir:      p.Dir,
			Commands: p.fetchCommands(),
			Note: "The only step with network, besides make vulncheck. GOTOOLCHAIN=local keeps Go on the version mise " +
				"installed, as make and CI do. Later fetches are make tidy and make install.",
		},
		{Name: "generate", Dir: p.Dir, Commands: []string{"make generate"}, Note: "Generates the mocks, offline."},
		{
			Name:     "fix",
			Dir:      p.Dir,
			Commands: []string{"make fix"},
			Note: "Runs modernize -fix, then golangci-lint run --fix. Fix code that fights a rule; //nolint only for a " +
				"genuine false positive, with the linter and the reason.",
		},
		{Name: "lint", Dir: p.Dir, Commands: []string{"make lint"}, Note: "The no-fix run is the source of truth."},
		{Name: "test", Dir: p.Dir, Commands: []string{"make build test", "make test-short"}, Note: test},
		{Name: "scan", Dir: p.Dir, Commands: []string{"make vulncheck"}, Note: "Finds no vulnerability."},
		p.smokeStep(),
		{
			Name:     "tidy",
			Dir:      p.Dir,
			Commands: []string{"make tidy", "git status --short"},
			Note:     "make tidy leaves no diff, and git status shows only the scaffold.",
		},
		p.reportStep(),
	}
}

func (p Plan) fetchCommands() []string {
	modules := []string{"cli", "kernel", "kernelrun", "log"}

	if p.Variant == HTTPService {
		modules = append(modules,
			"config/configloader", "config/configvalidator",
			"http/httpserver", "http/httprouter", "http/httphealth", "http/httpnegotiation", "http/httpvalidation",
		)
	}

	modules = append(modules, "telemetry")

	get := make([]string, len(modules))

	for i, m := range modules {
		get[i] = repoPath + m + "@latest"
	}

	return []string{
		"export GOTOOLCHAIN=local",
		"go get " + strings.Join(get, " "),
		"go get -tool go.uber.org/mock/mockgen@" + baked.MockgenVersion,
		"go get -tool golang.org/x/vuln/cmd/govulncheck@" + baked.GovulncheckVersion,
		"go mod tidy",
	}
}

func (p Plan) smokeStep() Step {
	build := `bin="$(mktemp -d)/app" && go build -o "$bin" .`

	if p.Variant == CLITool {
		return Step{
			Name:     "smoke",
			Dir:      p.Dir,
			Commands: []string{build, `"$bin" hello`},
			Note:     "Builds the binary outside the project and runs hello, which prints the greeting and exits 0.",
		}
	}

	return Step{
		Name: "smoke",
		Dir:  p.Dir,
		Commands: []string{
			build,
			`"$bin" serve`,
			"curl -i localhost:9090/healthz",
			"curl -i localhost:9090/readyz",
			"curl -i 'localhost:8080/hello?name=x'",
			"curl -i localhost:8080/missing",
		},
		Note: "make build proves compilation only. Run serve in the background or another terminal: /healthz and " +
			"/readyz answer 200, /hello answers JSON, and a missing path on 8080 answers a 404 with " +
			"application/problem+json. Ctrl-C must keep serving for the 5s drain delay while /readyz answers 503, then " +
			"drain and exit 0.",
	}
}

func (p Plan) reportStep() Step {
	next := "replace greeting and hello with the first real module; add a command with its own runners and its graph " +
		"test, as hello has."

	if p.Variant == HTTPService {
		next = "replace greeting and hello with the first real module, and its readiness check with a real " +
			"dependency's ping; add handlers by listing their constructors in the ProvideServer call of the server " +
			"package that serves them; add a server as a package of its own, as internal/public is; add a command " +
			"with its own runners and its graph test."
	}

	return Step{
		Name:     "report",
		Dir:      p.Dir,
		Commands: []string{"go list -m -f '{{.Path}} {{.Version}}' " + repoPath + "..."},
		Note: "Tell the user what was generated, the module versions pinned (the command lists them), which steps ran " +
			"and passed, and the next steps: " + next + " pkg docs <module> [topic] and pkg docs layout give the " +
			"recipes at the versions the project pins.",
	}
}

// WriteText writes the report for a person to read.
func (r Report) WriteText(w io.Writer) error {
	var b strings.Builder

	fmt.Fprintf(&b, "pkg new: %s, %s, in %s\n", r.Type, r.Layout, r.Dir)
	writeList(&b, fmt.Sprintf("Wrote %d:", len(r.Written)), r.Written)
	writeList(&b, fmt.Sprintf("Skipped %d that already existed:", len(r.Skipped)), r.Skipped)

	if len(r.RootAdditions) > 0 {
		fmt.Fprintf(&b, "\nRoot additions, in %s:\n", r.Root)

		for _, a := range r.RootAdditions {
			fmt.Fprintf(&b, "  %s: %s\n", a.File, strings.Join(a.Lines, ", "))

			if a.Command != "" {
				fmt.Fprintf(&b, "    command: %s\n", a.Command)
			}

			fmt.Fprintf(&b, "    %s\n", a.Note)
		}
	}

	writeList(&b, "Notes:", r.Notes)
	b.WriteString("\nSteps, in order:\n")

	for i, s := range r.Steps {
		fmt.Fprintf(&b, "%d. %s, in %s\n", i+1, s.Name, s.Dir)

		for _, c := range s.Commands {
			fmt.Fprintf(&b, "     %s\n", c)
		}

		fmt.Fprintf(&b, "   %s\n", s.Note)
	}

	if _, err := io.WriteString(w, b.String()); err != nil {
		return fmt.Errorf("writing the report: %w", err)
	}

	return nil
}

func writeList(b *strings.Builder, title string, items []string) {
	if len(items) == 0 {
		return
	}

	fmt.Fprintf(b, "\n%s\n", title)

	for _, item := range items {
		fmt.Fprintf(b, "  %s\n", item)
	}
}

// nonNil returns s, or an empty slice for nil, so JSON holds [] rather than null.
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}

	return s
}
