package readme

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// The sections and subsections the outlines name.
const (
	Configuration   = "Configuration"
	ExportedMembers = "Exported Members"
	Usage           = "Usage"
	TestHelpers     = "Test Helpers"
	Standalone      = "Standalone"
	WithFx          = "With fx"
	Running         = "Running"
	Commands        = "Commands"
)

// The columns the library outline's tables start or end with.
const (
	fieldColumn       = "Field"
	typeColumn        = "Type"
	nameColumn        = "Name"
	descriptionColumn = "Description"
)

// librarySections and commandSections are each outline's level-2 sections, in order.
var (
	librarySections = []string{Configuration, ExportedMembers, Usage, TestHelpers}
	commandSections = []string{Running, Commands}
)

// Problem is one way a README departs from its outline.
type Problem struct {
	// Line and Column place the problem, both from 1.
	Line, Column int
	// Message says what's wrong.
	Message string
}

// Lint returns every way d departs from the outline p picks, sorted by line and column. A directory with no outline
// has no problems.
func (d *Document) Lint(p Place) []Problem {
	var problems []Problem

	switch p.Outline {
	case None:
		return nil
	case Library:
		problems = d.lintLibrary(p)
	case Command:
		problems = d.lintCommand()
	}

	problems = append(problems, d.lintTables()...)

	slices.SortStableFunc(problems, func(a, b Problem) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
	})

	return problems
}

func (d *Document) lintLibrary(p Place) []Problem {
	required := []string{Configuration, ExportedMembers, Usage}

	if p.TestHelpers {
		required = append(required, TestHelpers)
	}

	problems := append(d.lintTitle(), d.lintSections(librarySections, required)...)

	if h, ok := d.Section(TestHelpers); ok && !p.TestHelpers {
		problems = append(problems, Problem{
			Line:    h.Line,
			Column:  1,
			Message: fmt.Sprintf("## %s, but %s holds no module", TestHelpers, p.TestHelpersDir()),
		})
	}

	if h, ok := d.Section(Configuration); ok {
		problems = append(problems, d.lintConfiguration(h)...)
	}

	if h, ok := d.Section(ExportedMembers); ok && !slices.ContainsFunc(d.TablesIn(h), Table.isMembers) {
		problems = append(problems, Problem{
			Line:    h.Line,
			Column:  1,
			Message: fmt.Sprintf("## %s has no table of %s and %s", ExportedMembers, nameColumn, descriptionColumn),
		})
	}

	if h, ok := d.Section(Usage); ok {
		problems = append(problems, d.lintUsage(h)...)
	}

	return problems
}

func (d *Document) lintCommand() []Problem {
	problems := append(d.lintTitle(), d.lintSections(commandSections, commandSections)...)

	if h, ok := d.Section(Running); ok {
		for _, line := range []string{"go run", "go install"} {
			if !strings.Contains(d.Text(h), line+" ") {
				problems = append(problems, Problem{
					Line:    h.Line,
					Column:  1,
					Message: fmt.Sprintf("## %s doesn't show the %s line", Running, line),
				})
			}
		}
	}

	if h, ok := d.Section(Commands); ok && !slices.ContainsFunc(d.Under(h), isLevel(3)) {
		problems = append(problems, Problem{
			Line:    h.Line,
			Column:  1,
			Message: fmt.Sprintf("## %s has no ### subsection per subcommand", Commands),
		})
	}

	return problems
}

// lintTitle reports a README that doesn't open with a level-1 title followed by an overview paragraph, and any other
// level-1 heading.
func (d *Document) lintTitle() []Problem {
	title, ok := d.Title()

	if !ok {
		return []Problem{{Line: 1, Column: 1, Message: "the README doesn't open with a level-1 title"}}
	}

	var problems []Problem

	if !d.overview {
		problems = append(
			problems,
			Problem{Line: title.Line, Column: 1, Message: "no overview paragraph after the title"},
		)
	}

	for _, h := range d.Headings[1:] {
		if h.Level == 1 {
			problems = append(problems, Problem{
				Line:    h.Line,
				Column:  1,
				Message: "a second level-1 heading: the title is the only one, and sections are level 2",
			})
		}
	}

	return problems
}

// lintSections reports each level-2 section that isn't in want, comes out of want's order or repeats one, and each of
// required that's missing, against the title's line.
func (d *Document) lintSections(want, required []string) []Problem {
	var problems []Problem

	first := map[string]int{}
	last := -1

	for _, h := range d.Headings {
		if h.Level != 2 {
			continue
		}

		i := slices.Index(want, h.Text)

		switch {
		case i < 0:
			problems = append(problems, Problem{
				Line:    h.Line,
				Column:  1,
				Message: fmt.Sprintf("## %s isn't in the outline, whose sections are %s", h.Text, listSections(want)),
			})

			continue
		case first[h.Text] > 0:
			problems = append(problems, Problem{
				Line:    h.Line,
				Column:  1,
				Message: fmt.Sprintf("a second ## %s section; the first is on line %d", h.Text, first[h.Text]),
			})

			continue
		case i < last:
			problems = append(problems, Problem{
				Line:    h.Line,
				Column:  1,
				Message: fmt.Sprintf("## %s comes before ## %s in the outline", h.Text, want[last]),
			})
		}

		first[h.Text] = h.Line
		last = max(last, i)
	}

	anchor := 1

	if title, ok := d.Title(); ok {
		anchor = title.Line
	}

	for _, name := range required {
		if first[name] == 0 {
			problems = append(
				problems,
				Problem{Line: anchor, Column: 1, Message: fmt.Sprintf("no ## %s section", name)},
			)
		}
	}

	return problems
}

// lintConfiguration reports a Configuration table starting with Field whose next column isn't Type or whose last isn't
// Description, against its header's line.
func (d *Document) lintConfiguration(section Heading) []Problem {
	var problems []Problem

	for _, t := range d.TablesIn(section) {
		if len(t.Header) == 0 || t.Header[0] != fieldColumn {
			continue
		}

		if len(t.Header) < 2 || t.Header[1] != typeColumn {
			problems = append(problems, Problem{
				Line:    t.Rows[0].Line,
				Column:  1,
				Message: fmt.Sprintf("a %s table starting with %s has %s next", Configuration, fieldColumn, typeColumn),
			})
		}

		if t.Header[len(t.Header)-1] != descriptionColumn {
			problems = append(problems, Problem{
				Line:   t.Rows[0].Line,
				Column: 1,
				Message: fmt.Sprintf("a %s table starting with %s has %s last",
					Configuration, fieldColumn, descriptionColumn),
			})
		}
	}

	return problems
}

// lintUsage reports a Usage section without Standalone before With fx, both level 3, against its heading's line, and
// a heading under it naming a topic an earlier one already names.
func (d *Document) lintUsage(usage Heading) []Problem {
	var (
		problems           []Problem
		standalone, withFx Heading
	)

	topics := map[string]Heading{}

	for _, h := range d.Under(usage) {
		if h.Level == 3 && h.Text == Standalone && standalone.Line == 0 {
			standalone = h
		}

		if h.Level == 3 && h.Text == WithFx && withFx.Line == 0 {
			withFx = h
		}

		topic := Topic(h.Text)

		if earlier, ok := topics[topic]; ok {
			problems = append(problems, Problem{
				Line:   h.Line,
				Column: 1,
				Message: fmt.Sprintf("%s %s names the same topic as line %d, so pkg docs couldn't tell them apart",
					strings.Repeat("#", h.Level), h.Text, earlier.Line),
			})

			continue
		}

		topics[topic] = h
	}

	for _, missing := range []struct {
		name string
		h    Heading
	}{{Standalone, standalone}, {WithFx, withFx}} {
		if missing.h.Line == 0 {
			problems = append(problems, Problem{
				Line:    usage.Line,
				Column:  1,
				Message: fmt.Sprintf("## %s has no ### %s subsection", Usage, missing.name),
			})
		}
	}

	if standalone.Line > 0 && withFx.Line > 0 && withFx.Line < standalone.Line {
		problems = append(problems, Problem{
			Line:    withFx.Line,
			Column:  1,
			Message: fmt.Sprintf("### %s comes before ### %s", WithFx, Standalone),
		})
	}

	return problems
}

// lintTables reports every table row whose column count differs from its header's, and every backtick in a cell.
func (d *Document) lintTables() []Problem {
	var problems []Problem

	for _, t := range d.Tables {
		want := t.Rows[0].Columns

		for _, row := range t.Rows {
			if row.Columns != want {
				problems = append(problems, Problem{
					Line:    row.Line,
					Column:  1,
					Message: fmt.Sprintf("the row has %d columns and its header %d", row.Columns, want),
				})
			}

			if row.Backtick > 0 {
				problems = append(problems, Problem{
					Line:    row.Line,
					Column:  row.Backtick,
					Message: "a backtick in a table cell: tables hold plain text",
				})
			}
		}
	}

	return problems
}

func (t Table) isMembers() bool {
	return slices.Equal(t.Header, []string{nameColumn, descriptionColumn})
}

func isLevel(level int) func(Heading) bool {
	return func(h Heading) bool { return h.Level == level }
}

func listSections(names []string) string {
	quoted := make([]string, len(names))

	for i, name := range names {
		quoted[i] = "## " + name
	}

	return strings.Join(quoted, ", ")
}
