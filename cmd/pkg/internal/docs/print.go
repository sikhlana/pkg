package docs

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"go.saifmahmud.name/pkg/cmd/pkg/internal/readme"
)

// noUsageNote precedes a README printed whole because it has no Usage section.
const noUsageNote = "pkg docs: this README predates the outline and has no Usage section, so here it is whole.\n\n"

// Sections returns the sections --section chooses, in their outline order.
func Sections() []string {
	return []string{readme.Configuration, readme.ExportedMembers, readme.TestHelpers}
}

// Print writes the part of a README a docs run asks for, as written: the Usage section, or with a topic the heading
// under Usage, at any depth, whose text matches it as topics compare, down to the next heading at its level or above,
// or with a section the Configuration, Exported Members or Test Helpers section. A README without a Usage section is
// written whole, after a note. Print reports whether it wrote the Usage section, which the caller follows with where
// the module's wiring goes.
func Print(w io.Writer, source []byte, topic, section string) (bool, error) {
	if topic != "" && section != "" {
		return false, ErrTopicAndSection
	}

	doc := readme.Parse(source)

	if section != "" {
		return false, printSection(w, doc, section)
	}

	usage, ok := doc.Section(readme.Usage)

	if !ok {
		return false, write(w, noUsageNote+string(source))
	}

	if topic == "" {
		return true, write(w, doc.Text(usage))
	}

	under := doc.Under(usage)

	i := slices.IndexFunc(under, func(h readme.Heading) bool { return readme.Topic(h.Text) == readme.Topic(topic) })

	if i < 0 {
		headings := make([]string, len(under))

		for j, h := range under {
			headings[j] = "  " + strings.Repeat("#", h.Level) + " " + h.Text
		}

		return false, fmt.Errorf("%w %q; the headings under Usage are:\n%s", ErrUnknownTopic, topic,
			strings.Join(headings, "\n"))
	}

	return false, write(w, doc.Text(under[i]))
}

func printSection(w io.Writer, doc *readme.Document, section string) error {
	names := Sections()

	i := slices.IndexFunc(names, func(name string) bool { return readme.Topic(name) == readme.Topic(section) })

	if i < 0 {
		return fmt.Errorf("%w %q: choose configuration, exported-members or test-helpers", ErrUnknownSection, section)
	}

	h, ok := doc.Section(names[i])

	if !ok {
		return fmt.Errorf("%w: ## %s", ErrNoSection, names[i])
	}

	return write(w, doc.Text(h))
}

// write writes text with its trailing blank lines trimmed to one line ending.
func write(w io.Writer, text string) error {
	if _, err := io.WriteString(w, strings.TrimRight(text, "\n")+"\n"); err != nil {
		return fmt.Errorf("printing: %w", err)
	}

	return nil
}
