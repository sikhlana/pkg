package check

import (
	"fmt"
	"slices"
	"strings"

	"go.saifmahmud.name/pkg/tools/release/internal/report"
)

// Module is the outcome for one changed library module.
type Module struct {
	Dir string
	// New reports that the module doesn't exist on the base branch and has never been released.
	New bool
	// Restored reports that the module doesn't exist on the base branch but was released before it was removed;
	// BaseVersion is its last release.
	Restored bool
	// BaseVersion is the VERSION on the base branch, or the last release for a restored module. It's empty when new or
	// missing.
	BaseVersion string
	// Version is the VERSION at the pull request head, empty when missing.
	Version string
	// LastRelease is the module's highest release, such as 0.3.0, empty when it has none.
	LastRelease string
	// RenamedFrom is the module path at LastRelease when go.mod now declares another one, and empty otherwise.
	RenamedFrom string
	// APIBase is the version gorelease compared against, or gorelease.BaseNone. It's empty when gorelease didn't run.
	APIBase string
	// APIReport is gorelease's output.
	APIReport string
}

// Report is the outcome of a check.
type Report struct {
	Base string
	// Modules are the changed library modules, sorted by directory.
	Modules []Module
	// Problems are every broken rule, repository-wide ones first.
	Problems []report.Problem
}

// Failed reports whether any rule is broken.
func (r Report) Failed() bool {
	return len(r.Problems) > 0
}

// Markdown renders the report for the job summary: a row per changed module with its base version, new version and
// outcome, the problems not tied to a changed module, each module's gorelease report, and each problem's other output.
func (r Report) Markdown() string {
	var b strings.Builder

	fmt.Fprintf(&b, "## Release check against %s\n\n", r.Base)

	if len(r.Modules) == 0 {
		b.WriteString("No library module changed.\n")
	} else {
		b.WriteString("| Module | Base | Version | Result |\n")
		b.WriteString("|--------|------|---------|--------|\n")

		for _, m := range r.Modules {
			fmt.Fprintf(
				&b,
				"| %s | %s | %s | %s |\n",
				m.Dir,
				m.base(),
				orNone(m.Version),
				report.Cell(r.outcome(m.Dir)),
			)
		}
	}

	if other := r.unattached(); len(other) > 0 {
		b.WriteString("\n### Repository\n\n")

		for _, p := range other {
			fmt.Fprintf(&b, "- %s\n", p.Message)
		}
	}

	for _, m := range r.Modules {
		if m.APIReport == "" {
			continue
		}

		b.WriteString(output(fmt.Sprintf("%s: API comparison against %s", m.Dir, m.APIBase), m.APIReport))
	}

	for _, p := range r.Problems {
		if p.Detail != "" && !r.printed(p) {
			b.WriteString(output(p.File+": "+p.Message, p.Detail))
		}
	}

	return b.String()
}

// output renders text, a tool's output, as a collapsed block under title.
func output(title, text string) string {
	return fmt.Sprintf("\n<details><summary>%s</summary>\n\n```text\n%s\n```\n\n</details>\n", title, text)
}

// printed reports whether p's detail is its module's gorelease report, which the report already shows.
func (r Report) printed(p report.Problem) bool {
	return slices.ContainsFunc(r.Modules, func(m Module) bool { return m.Dir == p.Module && m.APIReport == p.Detail })
}

func (r Report) outcome(dir string) string {
	var reasons []string

	for _, p := range r.Problems {
		if p.Module == dir {
			reasons = append(reasons, p.Message)
		}
	}

	if len(reasons) == 0 {
		return "pass"
	}

	return "fail: " + strings.Join(reasons, "; ")
}

func (r Report) unattached() []report.Problem {
	var problems []report.Problem

	for _, p := range r.Problems {
		if !r.listed(p.Module) {
			problems = append(problems, p)
		}
	}

	return problems
}

func (r Report) listed(dir string) bool {
	for _, m := range r.Modules {
		if dir != "" && m.Dir == dir {
			return true
		}
	}

	return false
}

func (m Module) base() string {
	switch {
	case m.New:
		return "new"
	case m.RenamedFrom != "":
		return m.LastRelease + " (renamed from " + m.RenamedFrom + ")"
	case m.Restored:
		return m.BaseVersion + " (last release)"
	default:
		return orNone(m.BaseVersion)
	}
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}

	return s
}
