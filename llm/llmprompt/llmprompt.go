// Package llmprompt renders a package's LLM prompts from markdown template files as one set, under
// a hermetic function allowlist and with a missing map key an error, so prompt text lives in files
// versioned with the code and every prompt renders the same way for the same data.
package llmprompt

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"text/template"
	"unicode/utf8"

	"github.com/Masterminds/sprig/v3"
)

// Set holds the prompts parsed from one file system, each named by its file name. It's safe for
// concurrent use.
type Set struct {
	templates *template.Template
}

// Parse reads every .md file at the root of fsys into one set of [text/template] templates, each
// named by its file name, so a prompt includes another with {{template "rules.md" .}}.
// Subdirectories aren't read, even one named like a prompt. Each file's single final newline, CRLF
// or LF, is dropped; nothing else is trimmed. Templates may call only the allowlisted functions, so
// a call to any other, such as env or now, fails to parse.
//
// It fails with [ErrNoPrompts] when fsys has no .md file at its root, with [ErrDuplicatePrompt]
// when a file defines a template named like another prompt file or defined in another file, and
// otherwise with the error of the first file that fails to read or parse, which names it.
func Parse(fsys fs.FS) (*Set, error) {
	names, err := promptNames(fsys)
	if err != nil {
		return nil, err
	}

	if len(names) == 0 {
		return nil, ErrNoPrompts
	}

	root := template.New("").Option("missingkey=error").Funcs(allowed())

	// owners maps each template name to the file that names it, prompt files first.
	owners := make(map[string]string, len(names))

	for _, name := range names {
		owners[name] = name
	}

	var text []byte

	for _, name := range names {
		if text, err = fs.ReadFile(fsys, name); err != nil {
			return nil, err
		}

		body := trimFinalNewline(string(text))

		if err = checkDefines(name, body, owners); err != nil {
			return nil, err
		}

		if _, err = root.New(name).Parse(body); err != nil {
			return nil, err
		}
	}

	return &Set{templates: root}, nil
}

// promptNames lists the .md files at the root of fsys, in name order, skipping any directory named
// like one.
func promptNames(fsys fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("listing prompts: %w", err)
	}

	var names []string

	for _, e := range entries {
		if !e.IsDir() && path.Ext(e.Name()) == ".md" {
			names = append(names, e.Name())
		}
	}

	return names, nil
}

// checkDefines fails when a file defines a template another file already names, as a prompt file
// or with its own define, which would silently replace it in the shared set; otherwise it records
// the file's defines in owners. The file is parsed on its own to list them.
func checkDefines(name, body string, owners map[string]string) error {
	t, err := template.New(name).Funcs(allowed()).Parse(body)
	if err != nil {
		return err
	}

	for _, defined := range t.Templates() {
		if defined.Name() == name {
			continue
		}

		if owner, ok := owners[defined.Name()]; ok {
			return fmt.Errorf("%w: %s in %s and %s", ErrDuplicatePrompt, defined.Name(), owner, name)
		}

		owners[defined.Name()] = name
	}

	return nil
}

// trimFinalNewline drops one final line ending, CRLF or LF.
func trimFinalNewline(text string) string {
	if trimmed, ok := strings.CutSuffix(text, "\r\n"); ok {
		return trimmed
	}

	return strings.TrimSuffix(text, "\n")
}

// Render executes the named prompt with data. A template reading a map key data lacks, as a field or
// with index, fails with an error naming the prompt, rather than rendering a placeholder; dig reads
// one that may be missing. A name not in the set fails with [ErrUnknownPrompt].
func (s *Set) Render(name string, data any) (string, error) {
	t := s.templates.Lookup(name)

	if t == nil || name == "" {
		return "", fmt.Errorf("%w: %q", ErrUnknownPrompt, name)
	}

	var b strings.Builder

	// The error names the template that failed, which may be a partial, so the prompt is added.
	if err := t.Execute(&b, data); err != nil {
		return "", fmt.Errorf("rendering %s: %w", name, err)
	}

	return b.String(), nil
}

// functions lists the [sprig.TxtFuncMap] functions prompts may call: each gives the same output
// for the same input, and none reads the clock, randomness, the environment, the network or the
// local time zone, or iterates a map in random order.
func functions() []string {
	return []string{
		// strings
		"trim", "trimPrefix", "trimSuffix", "upper", "lower", "title", "replace", "repeat", "contains",
		"hasPrefix", "hasSuffix", "quote", "squote", "indent", "nindent", "trunc", "wrap", "join", "split",
		"splitList",
		// lists
		"list", "first", "last", "rest", "initial", "append", "uniq", "has", "compact", "sortAlpha",
		// math
		"add", "sub", "mul", "div", "mod", "max", "min",
		// defaults
		"default", "empty", "coalesce", "ternary",
		// conversion
		"toString", "toJson", "toPrettyJson",
	}
}

// allowed returns the functions prompts may call: sprig's, but for four, and [index] and [dig].
// sprig's sortAlpha sorts a []string in place, and that's the caller's own list when a prompt passes
// it one. sprig's trunc counts bytes, so it can cut a character in two. Its toJson and toPrettyJson
// escape markup for HTML, and write nothing for a value they can't encode.
func allowed() template.FuncMap {
	all := sprig.TxtFuncMap()
	out := template.FuncMap{}

	for _, name := range functions() {
		out[name] = all[name]
	}

	out["trunc"], out["index"], out["dig"] = trunc, index, dig
	out["toJson"], out["toPrettyJson"] = toJSON(""), toJSON("  ")

	if sortAlpha, ok := all["sortAlpha"].(func(any) []string); ok {
		out["sortAlpha"] = func(list any) []string {
			if s, isStrings := list.([]string); isStrings {
				list = slices.Clone(s)
			}

			return sortAlpha(list)
		}
	}

	return out
}

// toJSON returns a function that encodes a value as JSON, each level indented by indent, or on one
// line when it's empty. It leaves <, > and & as they are, so a model reads markup and code as
// written, and fails for a value JSON can't hold.
func toJSON(indent string) func(v any) (string, error) {
	return func(v any) (string, error) {
		var b strings.Builder

		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", indent)

		if err := enc.Encode(v); err != nil {
			return "", err
		}

		return strings.TrimSuffix(b.String(), "\n"), nil
	}
}

// trunc returns the first count characters of s, or its last -count when count is negative. A
// character is a code point, and a string with no more of them is returned whole.
func trunc(count int, s string) string {
	if count < 0 {
		return s[offset(s, utf8.RuneCountInString(s)+count):]
	}

	return s[:offset(s, count)]
}

// offset returns where character n of s starts, counting from 0: the start of s for a negative n,
// and its end when s has no such character.
func offset(s string, n int) int {
	for i := range s {
		if n <= 0 {
			return i
		}

		n--
	}

	return len(s)
}
