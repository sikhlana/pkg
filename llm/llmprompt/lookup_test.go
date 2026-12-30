package llmprompt_test

import (
	"strings"
	"testing"
	"testing/fstest"
	"text/template"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/llm/llmprompt"
)

// tier is a map key of a named string type.
type tier string

// site is a value a prompt reaches through index, with a method on its pointer.
type site struct {
	Name string
	Tags map[string]string
}

func (s *site) Label() string {
	return "site " + s.Name
}

// lookupData is what the lookup prompts read. Every key that's missing from it starts with "no-".
func lookupData() map[string]any {
	return map[string]any{
		"tenant-id": "acme",
		"nothing":   nil,
		"Texts":     map[string]string{"a-b": "text"},
		"Counts":    map[string]int{"a-b": 7},
		"Codes":     map[int]string{404: "not found"},
		"Tiers":     map[tier]string{"gold": "first"},
		"NilMap":    map[string]string(nil),
		"Pointer":   &map[string]string{"a-b": "pointed"},
		"NilPtr":    (*map[string]string)(nil),
		"Sites":     []site{{Name: "one", Tags: map[string]string{"a-b": "tagged"}}, {Name: "two"}},
		"Pair":      [2]string{"left", "right"},
		"Word":      "word",
		"Number":    5,
		"key":       "tenant-id",
	}
}

// render parses text as a prompt and renders it with data.
func render(t *testing.T, text string, data any) (string, error) {
	t.Helper()

	set, err := llmprompt.Parse(fstest.MapFS{"answer.md": file(text)})
	require.NoError(t, err)

	return set.Render("answer.md", data)
}

func TestIndexFailsOnAMissingKey(t *testing.T) {
	for name, text := range map[string]string{
		"any values":       `{{index . "no-key"}}`,
		"string values":    `{{index .Texts "no-key"}}`,
		"int values":       `{{index .Counts "no-key"}}`,
		"int keys":         `{{index .Codes 500}}`,
		"a nested key":     `{{index . "Texts" "no-key"}}`,
		"a nil map":        `{{index .NilMap "no-key"}}`,
		"through a slice":  `{{index .Sites 1 | printf "%v"}}{{index (index .Sites 1).Tags "no-key"}}`,
		"a key piped in":   `{{"no-key" | index .Texts}}`,
		"a key held apart": `{{$k := "no-key"}}{{index . $k}}`,
		"inside default":   `{{default "unknown" (index . "no-key")}}`,
	} {
		t.Run(name, func(t *testing.T) {
			got, err := render(t, text, lookupData())

			require.ErrorContains(t, err, "rendering answer.md")
			require.ErrorContains(t, err, "map has no entry for key")
			assert.Empty(t, got)
		})
	}
}

// index only differs from text/template's own on a missing key.
func TestIndexIsOtherwiseTheBuiltin(t *testing.T) {
	for name, text := range map[string]string{
		"a key":                       `{{index . "tenant-id"}}`,
		"a key held apart":            `{{index . .key}}`,
		"a key holding nil":           `{{index . "nothing"}}`,
		"string values":               `{{index .Texts "a-b"}}`,
		"int values":                  `{{index .Counts "a-b"}}`,
		"int keys":                    `{{index .Codes 404}}`,
		"a pointer to a map":          `{{index .Pointer "a-b"}}`,
		"several keys":                `{{index . "Texts" "a-b"}}`,
		"no keys":                     `{{index .Texts}}`,
		"a slice element":             `{{(index .Sites 1).Name}}`,
		"a pointer method":            `{{(index .Sites 0).Label}}`,
		"an array element":            `{{index .Pair 1}}`,
		"a byte of a string":          `{{index .Word 0}}`,
		"a map in a slice element":    `{{index (index .Sites 0).Tags "a-b"}}`,
		"an index out of range":       `{{index .Sites 2}}`,
		"an index past the range":     `{{index .Sites 3}}`,
		"a negative index":            `{{index .Sites -1}}`,
		"a slice indexed by a string": `{{index .Sites "a"}}`,
		"a slice indexed by nil":      `{{index .Sites .nothing}}`,
		"a key of another type":       `{{index .Texts 1}}`,
		"a key of a named type":       `{{index .Tiers "gold"}}`,
		"a nil key":                   `{{index .Texts .nothing}}`,
		"a nil map pointer":           `{{index .NilPtr "a-b"}}`,
		"nil":                         `{{index .nothing "a"}}`,
		"a number":                    `{{index .Number 0}}`,
	} {
		t.Run(name, func(t *testing.T) {
			var want strings.Builder

			wantErr := template.Must(template.New("answer.md").Parse(text)).Execute(&want, lookupData())
			got, err := render(t, text, lookupData())

			if wantErr != nil {
				t.Logf("builtin: %v", wantErr)
				t.Logf("prompt:  %v", err)
				require.Error(t, err)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, want.String(), got)
		})
	}
}

func TestDigReadsAnOptionalKey(t *testing.T) {
	for name, tt := range map[string]struct {
		text string
		want string
	}{
		"there":                    {`{{dig "tenant-id" "unknown" .}}`, "acme"},
		"missing":                  {`{{dig "no-key" "unknown" .}}`, "unknown"},
		"holding nil":              {`{{dig "nothing" "unknown" .}}`, "unknown"},
		"string values":            {`{{dig "a-b" "unknown" .Texts}} {{dig "no-key" "unknown" .Texts}}`, "text unknown"},
		"int values":               {`{{dig "a-b" 0 .Counts}} {{dig "no-key" "none" .Counts}}`, "7 none"},
		"int keys":                 {`{{dig 404 "unknown" .Codes}} {{dig 500 "unknown" .Codes}}`, "not found unknown"},
		"nested":                   {`{{dig "Texts" "a-b" "unknown" .}} {{dig "Texts" "no-key" "unknown" .}}`, "text unknown"},
		"a missing section":        {`{{dig "no-section" "no-key" "unknown" .}}`, "unknown"},
		"a section holding nil":    {`{{dig "nothing" "no-key" "unknown" .}}`, "unknown"},
		"a nil map":                {`{{dig "a-b" "unknown" .NilMap}}`, "unknown"},
		"a nil pointer to a map":   {`{{dig "a-b" "unknown" .NilPtr}}`, "unknown"},
		"a pointer to a map":       {`{{dig "a-b" "unknown" .Pointer}}`, "pointed"},
		"a map piped in":           {`{{. | dig "no-key" "unknown"}}`, "unknown"},
		"a condition":              {`{{if dig "no-key" "" .}}yes{{else}}no{{end}}`, "no"},
		"a default that's a value": {`{{index (dig "no-key" .Texts .) "a-b"}}`, "text"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := render(t, tt.text, lookupData())

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDigFailsOnWhatIsntAMap(t *testing.T) {
	for name, tt := range map[string]struct {
		text string
		want string
	}{
		"a string":              {`{{dig "a" "unknown" .Word}}`, "can't read a key from a value of type string"},
		"a section of a string": {`{{dig "Word" "a" "unknown" .}}`, "can't read a key from a value of type string"},
		"a slice":               {`{{dig 0 "unknown" .Sites}}`, "can't read a key from a value of type []llmprompt_test.site"},
		"a key of another type": {`{{dig 1 "unknown" .Texts}}`, "value has type int; should be string"},
		"too few arguments":     {`{{dig "a" .}}`, "wants at least 3"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := render(t, tt.text, lookupData())

			require.ErrorContains(t, err, "rendering answer.md")
			assert.ErrorContains(t, err, tt.want)
		})
	}
}
