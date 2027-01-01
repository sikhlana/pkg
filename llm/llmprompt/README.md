# llm/llmprompt

Renders a package's LLM prompts from markdown template files as one set, so prompt text lives in files versioned with the code, a prompt can include another by file name, and every prompt renders under the same hermetic function set with a missing map key an error.

## Configuration

None. Prompts are files the developer embeds; there's nothing for an operator to set.

## Exported Members

| Name | Description |
|------|-------------|
| Parse | Reads every .md file at the root of a file system into one Set, each named by its file name, dropping each file's single final newline, CRLF or LF. Subdirectories aren't read. A call to a function outside the allowlist fails to parse. Fails with ErrNoPrompts when there's no .md file at the root, with ErrDuplicatePrompt when a file defines a template named like another prompt file or defined in another file, or with the error of the file that fails, which names it. |
| Set | The prompts parsed from one file system. Safe for concurrent use. |
| Set.Render | Executes one prompt with data. Reading a map key the data lacks fails with an error naming the prompt. Fails with ErrUnknownPrompt for a name not in the set. |
| ErrNoPrompts | No .md file at the file system's root, as an embedded prompts/*.md passed without fs.Sub gives. |
| ErrDuplicatePrompt | A define in one prompt file named like another prompt file or like a define in another file, which would silently replace it. The error names both files. |
| ErrUnknownPrompt | A prompt name that isn't in the set. |

Templates are Go's text/template, with these functions, each giving the same output for the same input. All but trunc, dig, toJson and toPrettyJson are [sprig](https://masterminds.github.io/sprig/)'s:

| Group | Functions |
|-------|-----------|
| Strings | trim, trimPrefix, trimSuffix, upper, lower, title, replace, repeat, contains, hasPrefix, hasSuffix, quote, squote, indent, nindent, trunc, wrap, join, split, splitList |
| Lists | list, first, last, rest, initial, append, uniq, has, compact, sortAlpha |
| Math | add, sub, mul, div, mod, max, min |
| Defaults | default, empty, coalesce, ternary, dig |
| Conversion | toString, toJson, toPrettyJson |

Nothing that reads the clock, randomness, the environment, the network or the local time zone is offered, and neither is anything that iterates a map in random order, such as keys. sprig's own HermeticTxtFuncMap still has several of those, so the set is an explicit allowlist.

trunc counts characters, where sprig's counts bytes, so it never cuts one in two: `{{trunc 200 .Body}}` keeps the first 200 and `{{trunc -200 .Body}}` the last 200. A character is a Unicode code point, so an emoji made of several can still lose some of them.

toJson and toPrettyJson write `<`, `>` and `&` as they are, where sprig's write `\u003c`, `\u003e` and `\u0026`, so a model reads code and tagged text as written. A value JSON can't hold, such as NaN or a channel, fails the render, where sprig's write nothing.

Reading a map key the data lacks fails the render, whether as a field, `{{.Tenant}}`, or through index, which reads a key that isn't an identifier: `{{index . "tenant-id"}}`. text/template's own index renders `<no value>`, nothing or a 0 there. For a key that may be missing, dig takes a default before the map: `{{dig "tenant-id" "unknown" .}}`, or `{{dig "site" "tenant-id" "unknown" .}}` for one in a nested map. It gives the default for a key that's missing or holds nil, and reads a map of any type, where sprig's takes only a map[string]any.

Upgrading to 0.2.0: a template that reads an optional key as `{{default "unknown" (index . "tenant-id")}}`, or tests one with `{{if index . "tenant-id"}}`, now fails when the key is missing. Write `{{dig "tenant-id" "unknown" .}}` and `{{if dig "tenant-id" "" .}}` instead.

Upgrading to 0.3.0: a prompt that uses toJson or toPrettyJson on text holding `<`, `>` or `&` renders differently, so refresh any test or cached answer that holds the old text.

## Usage

### Standalone

Keep a package's prompts beside it and embed them. `//go:embed prompts/*.md` puts them under `prompts/`, so take the subtree before parsing; passing the embedded FS as it is fails with ErrNoPrompts:

```go
//go:embed prompts/*.md
var prompts embed.FS

type Summariser struct {
	prompts *llmprompt.Set
}

func NewSummariser() (*Summariser, error) {
	files, err := fs.Sub(prompts, "prompts")
	if err != nil {
		return nil, err
	}

	set, err := llmprompt.Parse(files)
	if err != nil {
		return nil, err
	}

	return &Summariser{prompts: set}, nil
}

type summaryData struct {
	Tenant string
	Topics []string
}

func (s *Summariser) Prompt(tenant string, topics []string) (string, error) {
	return s.prompts.Render("summarise.md", summaryData{Tenant: tenant, Topics: topics})
}
```

With `prompts/summarise.md`:

```markdown
Summarise this week's activity for {{.Tenant}}, covering {{join ", " .Topics}}.

{{template "rules.md" .}}
```

and `prompts/rules.md` holding the rules every prompt in the package shares. Rendering with a struct catches a misspelt field when the template runs; with a map, a missing key fails rather than rendering `<no value>`.

### With fx

llmprompt has no Module. A package parses its prompts once in the constructor the graph provides, as `NewSummariser` above does, so a template that fails to parse fails the app at startup:

```go
var Module = fx.Module("summariser", fx.Provide(NewSummariser))
```
