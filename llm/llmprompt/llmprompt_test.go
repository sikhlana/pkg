package llmprompt_test

import (
	"strconv"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/llm/llmprompt"
)

func file(text string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(text)}
}

func TestRenderIncludesPartial(t *testing.T) {
	set, err := llmprompt.Parse(fstest.MapFS{
		"answer.md": file("Answer for {{.Tenant}}.\n{{template \"rules.md\" .}}\n"),
		"rules.md":  file("Be brief, {{.Tenant}}.\n"),
	})
	require.NoError(t, err)

	got, err := set.Render("answer.md", map[string]string{"Tenant": "acme"})
	require.NoError(t, err)

	assert.Equal(t, "Answer for acme.\nBe brief, acme.", got)
}

func TestRenderKeepsInnerWhitespace(t *testing.T) {
	set, err := llmprompt.Parse(fstest.MapFS{"answer.md": file("\n  indented\n\n")})
	require.NoError(t, err)

	got, err := set.Render("answer.md", nil)
	require.NoError(t, err)

	assert.Equal(t, "\n  indented\n", got)
}

func TestRenderDropsFinalCRLF(t *testing.T) {
	set, err := llmprompt.Parse(fstest.MapFS{"answer.md": file("line one\r\nline two\r\n")})
	require.NoError(t, err)

	got, err := set.Render("answer.md", nil)
	require.NoError(t, err)

	assert.Equal(t, "line one\r\nline two", got)
}

func TestParseIgnoresSubdirectories(t *testing.T) {
	set, err := llmprompt.Parse(fstest.MapFS{
		"answer.md":       file("top"),
		"nested/other.md": file("{{"),
	})
	require.NoError(t, err)

	_, err = set.Render("nested/other.md", nil)
	require.ErrorIs(t, err, llmprompt.ErrUnknownPrompt)
}

func TestParseNamesBrokenTemplate(t *testing.T) {
	_, err := llmprompt.Parse(fstest.MapFS{"answer.md": file("{{ .Tenant ")})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "answer.md")
}

func TestParseWithoutPrompts(t *testing.T) {
	_, err := llmprompt.Parse(fstest.MapFS{"prompts/answer.md": file("hello")})
	require.ErrorIs(t, err, llmprompt.ErrNoPrompts)
}

func TestRenderWithStringHelpers(t *testing.T) {
	set, err := llmprompt.Parse(
		fstest.MapFS{"list.md": file(`{{join ", " .Items}} {{upper .Name | trunc 3}} {{default "none" .Missing}}`)},
	)
	require.NoError(t, err)

	got, err := set.Render("list.md", map[string]any{"Items": []string{"a", "b"}, "Name": "acme", "Missing": ""})
	require.NoError(t, err)

	assert.Equal(t, "a, b ACM none", got)
}

func TestRenderLeavesTheDataAsItWas(t *testing.T) {
	set, err := llmprompt.Parse(
		fstest.MapFS{"topics.md": file(`{{join ", " .Topics}} / {{sortAlpha .Topics | join ", "}}`)},
	)
	require.NoError(t, err)

	topics := []string{"b", "a"}

	for range 2 {
		got, renderErr := set.Render("topics.md", map[string]any{"Topics": topics})
		require.NoError(t, renderErr)
		assert.Equal(t, "b, a / a, b", got)
	}

	assert.Equal(t, []string{"b", "a"}, topics)
}

// Under -race, as make test runs, a render that writes to the set or to the list they share is reported too.
func TestRenderConcurrently(t *testing.T) {
	set, err := llmprompt.Parse(
		fstest.MapFS{"topics.md": file(`{{.Tenant}}: {{sortAlpha .Topics | join ", "}}`)},
	)
	require.NoError(t, err)

	var (
		wg     sync.WaitGroup
		topics = []string{"c", "b", "a"}
		got    = make([]string, 8)
		errs   = make([]error, len(got))
	)

	for i := range got {
		wg.Go(func() {
			got[i], errs[i] = set.Render("topics.md", map[string]any{"Tenant": i, "Topics": topics})
		})
	}

	wg.Wait()

	for i := range got {
		require.NoError(t, errs[i])
		assert.Equal(t, strconv.Itoa(i)+": a, b, c", got[i])
	}
}

func TestParseRefusesNonDeterministicFunctions(t *testing.T) {
	for _, call := range []string{
		`{{env "HOME"}}`, `{{now}}`, `{{ago .}}`, `{{randInt 1 9}}`, `{{shuffle "abc"}}`, `{{uuidv4}}`,
		`{{genPrivateKey "rsa"}}`, `{{keys .}}`,
	} {
		t.Run(call, func(t *testing.T) {
			_, err := llmprompt.Parse(fstest.MapFS{"answer.md": file(call)})
			require.Error(t, err)
			assert.Contains(t, err.Error(), "not defined")
		})
	}
}

func TestEveryAllowedFunctionExists(t *testing.T) {
	for _, name := range llmprompt.Functions() {
		_, err := llmprompt.Parse(fstest.MapFS{"answer.md": file("{{if false}}{{" + name + "}}{{end}}")})
		require.NoError(t, err, name)
	}
}

func TestRenderFailsOnMissingKey(t *testing.T) {
	set, err := llmprompt.Parse(fstest.MapFS{"answer.md": file("Hello {{.Tenant}}")})
	require.NoError(t, err)

	_, err = set.Render("answer.md", map[string]string{"Other": "x"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "answer.md")
}

func TestRenderUnknownPrompt(t *testing.T) {
	set, err := llmprompt.Parse(fstest.MapFS{"answer.md": file("hi")})
	require.NoError(t, err)

	_, err = set.Render("missing.md", nil)
	require.ErrorIs(t, err, llmprompt.ErrUnknownPrompt)
}

func TestRenderNamesThePromptForAPartialsMissingKey(t *testing.T) {
	set, err := llmprompt.Parse(fstest.MapFS{
		"answer.md": file(`{{template "rules.md" .}}`),
		"rules.md":  file("Hello {{.Tenant}}"),
	})
	require.NoError(t, err)

	_, err = set.Render("answer.md", map[string]string{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "answer.md")
}

func TestParseRefusesDefinesNamedLikePrompts(t *testing.T) {
	_, err := llmprompt.Parse(fstest.MapFS{
		"rules.md":    file("Be terse."),
		"z_answer.md": file(`{{define "rules.md"}}draft{{end}}{{template "rules.md"}}`),
	})
	require.ErrorIs(t, err, llmprompt.ErrDuplicatePrompt)
	assert.Contains(t, err.Error(), "rules.md")
	assert.Contains(t, err.Error(), "z_answer.md")
}

func TestParseRefusesPartialsDefinedTwice(t *testing.T) {
	_, err := llmprompt.Parse(fstest.MapFS{
		"a.md": file(`{{define "header"}}A header{{end}}A: {{template "header"}}`),
		"b.md": file(`{{define "header"}}B header{{end}}B: {{template "header"}}`),
	})
	require.ErrorIs(t, err, llmprompt.ErrDuplicatePrompt)
	assert.Contains(t, err.Error(), "a.md")
	assert.Contains(t, err.Error(), "b.md")
}

func TestParseSkipsDirectoriesNamedLikePrompts(t *testing.T) {
	set, err := llmprompt.Parse(fstest.MapFS{"p.md": file("prompt"), "old.md/a.txt": file("x")})
	require.NoError(t, err)

	got, err := set.Render("p.md", nil)
	require.NoError(t, err)
	assert.Equal(t, "prompt", got)
}
