package urlmask_test

import (
	"bytes"
	"cmp"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/url/urlmask"
)

var queryScenarios = []struct {
	name  string
	query string
	want  string
}{
	{"keys keep their order", "token=abc&email=a@b.c", "token=***&email=***"},
	{"a repeated key keeps its count", "a=1&b=2&a=3", "a=***&b=***&a=***"},
	{"keys stay escaped as written", "a%20b=1&c+d=2", "a%20b=***&c+d=***"},
	{"a value with an inner equals sign", "sig=a=b", "sig=***"},
	{"a value that isn't validly escaped", "token=%zz&lang=en", "token=***&lang=***"},
	{"a bare token between keyed entries", "lang=en&eyJhbGciOiJIUzI1NiJ9.payload.sig&page=2", "lang=***&***&page=***"},
	{"a padded base64 token", "cmVzZXQ6dXNlcjQyOnMzY3IzdC1ub25jZSE=", "***"},
	{"an empty value", "token=", "***"},
	{"a value of equals signs", "token===", "***"},
	{"empty entries", "a=1&&b=2", "a=***&&b=***"},
	{"a token before a semicolon", "s3cr3t;a=1", "***;a=***"},
	{"mixed separators", "a=1;b=2&c=3", "a=***;b=***&c=***"},
	{"a bare query", "a=1;tok&b=2", "a=***;***&b=***"},
	{"a secret used as a query key", "sk_live_abc=1", "sk_live_abc=***"},
}

var urlScenarios = []struct {
	name string
	in   string
	want string
}{
	{
		"a session ID in a path parameter",
		"https://example.com/app/cart;jsessionid=8F3A1C/items",
		"https://example.com/app/cart;jsessionid=***/items",
	},
	{"several parameters, one bare", "https://example.com/a;x=1;tok/b", "https://example.com/a;x=***;***/b"},
	{"escaped characters in the path", "https://example.com/a%20b/p%2Fq;k=v", "https://example.com/a%20b/p%2Fq;k=***"},
	{"a username and password", "https://alice:hunter2@example.com/x", "https://alice:xxxxx@example.com/x"},
	{"a username alone", "https://alice@example.com/x", "https://alice@example.com/x"},
	{
		"an access token in the fragment",
		"https://example.com/cb?state=1#access_token=SECRET",
		"https://example.com/cb?state=***",
	},
	{"a URL with nothing to mask", "https://example.com:8443/a/b", "https://example.com:8443/a/b"},
	{
		"everything at once",
		"https://alice:pw@example.com:8443/a;sid=1/b?x=1&tok#frag",
		"https://alice:xxxxx@example.com:8443/a;sid=***/b?x=***&***",
	},
	{"an opaque URL", "mailto:alice@example.com", "mailto:***"},
	{"credentials in an opaque URL", "https:alice:hunter2@example.com/x", "https:***"},
	{"an unparseable URL string", "https://alice:hunter2@app example.com/?token=abc", "***"},
	{"an empty string", "", ""},
	{"a token in a path segment", "https://example.com/reset/8F3A1C", "https://example.com/reset/8F3A1C"},
	{"a relative reference", "/cb;sid=1?code=abc#state", "/cb;sid=***?code=***"},
	{"the scheme comes out lowercase", "HTTPS://Example.com/x?t=1", "https://Example.com/x?t=***"},
	{
		"an escaped semicolon in a path segment",
		"https://example.com/a%3Bjsessionid=8F3A1C",
		"https://example.com/a%3Bjsessionid=8F3A1C",
	},
	{
		"an ampersand in a path parameter",
		"https://example.com/cart;token=ab&id=cd",
		"https://example.com/cart;token=***&id=***",
	},
	{
		"an escaped slash in a value, in a path that isn't validly escaped",
		"https://example.com/café;token=ab%2FSECRET/items",
		"https://example.com/caf%C3%A9;token=***/items",
	},
	{
		"an escaped slash in a bare parameter, in a path that isn't validly escaped",
		"https://example.com/café;ab%2FSECRET",
		"https://example.com/caf%C3%A9;***",
	},
	{
		// net/url prints this ; unescaped, so what follows it reads as a parameter.
		"an escaped semicolon in a path that isn't validly escaped",
		"https://example.com/café%3Btoken=SECRET",
		"https://example.com/caf%C3%A9;token=***",
	},
	{
		"an escaped semicolon in a path only a value makes not validly escaped",
		"https://example.com/a%3Bsid=SECRET;token=é%2FSECRET",
		"https://example.com/a;sid=***;token=***",
	},
}

type scenario struct {
	name string
	in   string
	want string
}

func scenarios() []scenario {
	all := make([]scenario, 0, len(queryScenarios)+len(urlScenarios))

	for _, s := range queryScenarios {
		all = append(all, scenario{
			name: "query: " + s.name,
			in:   "https://example.com/p?" + s.query,
			want: "https://example.com/p?" + s.want,
		})
	}

	for _, s := range urlScenarios {
		all = append(all, scenario(s))
	}

	return all
}

func TestMasking(t *testing.T) {
	for _, s := range scenarios() {
		t.Run(s.name, func(t *testing.T) {
			assert.Equal(t, s.want, urlmask.Raw(s.in), "Raw")

			u, err := url.Parse(s.in)
			if err != nil {
				return
			}

			assert.Equal(t, s.want, urlmask.URL(u), "URL")
		})
	}
}

func TestQuery(t *testing.T) {
	for _, s := range queryScenarios {
		t.Run(s.name, func(t *testing.T) {
			assert.Equal(t, s.want, urlmask.Query(s.query))
		})
	}
}

func TestURLNil(t *testing.T) {
	assert.Empty(t, urlmask.URL(nil))
}

// String prints Path when RawPath isn't an encoding of it, so that's what has to be masked.
func TestURLWithARawPathThatDisagrees(t *testing.T) {
	for _, raw := range []string{"/café;token=x", "/cart;token=x", "/%zz;token=x"} {
		t.Run(raw, func(t *testing.T) {
			u := &url.URL{Scheme: "https", Host: "example.com", Path: "/cart;token=SECRET", RawPath: raw}

			assert.Equal(t, "https://example.com/cart;token=***", urlmask.URL(u))
		})
	}
}

func TestURLLeavesCallerUnchanged(t *testing.T) {
	u, err := url.Parse("https://alice:hunter2@example.com/a%2Fb;sid=1/c?token=abc#access_token=SECRET")
	require.NoError(t, err)

	before := *u
	user := *u.User

	urlmask.URL(u)

	assert.Equal(t, before, *u)
	assert.Equal(t, user, *u.User)
}

func TestValue(t *testing.T) {
	u, err := url.Parse("https://alice:pw@example.com/?t=1")
	require.NoError(t, err)

	tests := []struct {
		name string
		u    *url.URL
		want string
	}{
		{
			"a URL with a password and a query",
			u,
			`level=INFO msg=request url="https://alice:xxxxx@example.com/?t=***"` + "\n",
		},
		{"a nil URL", nil, `level=INFO msg=request url=""` + "\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer

			logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{
				ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
					if len(groups) == 0 && a.Key == slog.TimeKey {
						return slog.Attr{}
					}

					return a
				},
			}))

			logger.Info("request", slog.Any("url", urlmask.Value(tt.u)))

			assert.Equal(t, tt.want, buf.String())
		})
	}
}

func TestMaskerQuery(t *testing.T) {
	tests := []struct {
		name  string
		show  []string
		query string
		want  string
	}{
		{"listed and unlisted names", []string{"page", "lang"}, "page=2&token=abc&lang=en", "page=2&token=***&lang=en"},
		{"a repeated name", []string{"id"}, "id=1&id=2", "id=1&id=2"},
		{"a listed name without a value", []string{"page", "draft"}, "page=&draft&tok", "page=&draft&***"},
		{"nothing listed", nil, "page=2&tok", "page=***&***"},
		{"an escaped name", []string{"page"}, "pa%67e=2", "pa%67e=2"},
		{"a plus sign is a space", []string{"a b"}, "a+b=1&a%20b=2", "a+b=1&a%20b=2"},
		{"a listed plus sign", []string{"a+b"}, "a+b=1&a%2Bb=2", "a+b=***&a%2Bb=2"},
		{"another case", []string{"page"}, "Page=2", "Page=***"},
		{"an undecodable name", []string{"page", "pa%zz"}, "pa%zz=2", "pa%zz=***"},
		{"an undecodable bare name", []string{"pa%zz"}, "pa%zz", "***"},
		{"an undecodable value", []string{"page"}, "page=%zz", "page=%zz"},
		{"a value with an inner equals sign", []string{"sig"}, "sig=a=b", "sig=a=b"},
		{"a token after a semicolon", []string{"page"}, "page=2;s3cr3t;token=abc", "page=2;***;token=***"},
		{"empty entries", []string{"page"}, "page=2&&tok", "page=2&&***"},
		{"a listed name inside a value", []string{"page"}, "next=page", "next=***"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := urlmask.New(tt.show...)

			assert.Equal(t, tt.want, m.Query(tt.query), "Query")
			assert.Equal(t, "https://example.com/p?"+tt.want, m.Raw("https://example.com/p?"+tt.query), "Raw")
		})
	}
}

func TestMaskerURL(t *testing.T) {
	tests := []struct {
		name string
		show []string
		in   string
		want string
	}{
		{
			"a path parameter",
			[]string{"v"},
			"https://example.com/cart;v=2;jsessionid=8F3A1C",
			"https://example.com/cart;v=2;jsessionid=***",
		},
		{
			"a path parameter without a value",
			[]string{"draft"},
			"https://example.com/cart;draft;tok/items",
			"https://example.com/cart;draft;***/items",
		},
		{
			"an escaped path parameter name",
			[]string{"v"},
			"https://example.com/cart;%76=2%2F3",
			"https://example.com/cart;%76=2%2F3",
		},
		{
			"a plus sign in a path parameter name is itself",
			[]string{"a b"},
			"https://example.com/cart;a+b=1;a%20b=2",
			"https://example.com/cart;a+b=***;a%20b=2",
		},
		{
			"what follows an ampersand in a listed path parameter",
			[]string{"id"},
			"https://example.com/cart;id=1&token=SECRET&id=2;id=3",
			"https://example.com/cart;id=1&token=***&id=***;id=3",
		},
		{
			"a listed name after an ampersand in a path parameter",
			[]string{"id"},
			"https://example.com/cart;token=ab&id=cd",
			"https://example.com/cart;token=***&id=***",
		},
		{
			"a listed name after a bare token and an ampersand",
			[]string{"id"},
			"https://example.com/cart;s3cr3t&id=1;&id=2",
			"https://example.com/cart;***&id=***;&id=***",
		},
		{
			"a listed path parameter without a value, before an ampersand",
			[]string{"draft"},
			"https://example.com/cart;draft&s3cr3t",
			"https://example.com/cart;draft&***",
		},
		{
			"an unlisted value in a path that isn't validly escaped",
			[]string{"id"},
			"https://example.com/café;id=1;token=ab%2FSECRET",
			"https://example.com/caf%C3%A9;id=1;token=***",
		},
		{
			"one list for the path and the query",
			[]string{"id"},
			"https://example.com/a;id=1;sid=2/b?id=3&token=4",
			"https://example.com/a;id=1;sid=***/b?id=3&token=***",
		},
		{
			"a password and a fragment that hold listed names",
			[]string{"alice", "id"},
			"https://alice:id=1@example.com/#id=1",
			"https://alice:xxxxx@example.com/",
		},
		{"an opaque URL", []string{"id"}, "mailto:id=1?id=2", "mailto:***"},
		{"an unparseable URL string", []string{"id"}, "https://app example.com/?id=1", "***"},
		{"an empty string", []string{"id"}, "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := urlmask.New(tt.show...)

			assert.Equal(t, tt.want, m.Raw(tt.in), "Raw")

			u, err := url.Parse(tt.in)
			if err != nil {
				return
			}

			before := *u

			assert.Equal(t, tt.want, m.URL(u), "URL")
			assert.Equal(t, before, *u, "the caller's URL")
		})
	}
}

func TestMaskerURLNil(t *testing.T) {
	assert.Empty(t, urlmask.New("id").URL(nil))
}

func TestMaskerWithoutNamesMasksAsTheFunctions(t *testing.T) {
	maskers := map[string]urlmask.Masker{"New": urlmask.New(), "the zero Masker": {}}

	for name, m := range maskers {
		t.Run(name, func(t *testing.T) {
			for _, s := range scenarios() {
				assert.Equal(t, urlmask.Raw(s.in), m.Raw(s.in), "Raw: %s", s.name)

				u, err := url.Parse(s.in)
				if err != nil {
					continue
				}

				assert.Equal(t, urlmask.URL(u), m.URL(u), "URL: %s", s.name)
				assert.Equal(t, urlmask.Value(u).LogValue(), m.Value(u).LogValue(), "Value: %s", s.name)
			}

			for _, s := range queryScenarios {
				assert.Equal(t, urlmask.Query(s.query), m.Query(s.query), "Query: %s", s.name)
			}
		})
	}
}

func TestMaskerValueMasksWhenHandled(t *testing.T) {
	u, err := url.Parse("https://example.com/?page=1&token=abc")
	require.NoError(t, err)

	v := urlmask.New("page").Value(u)

	// Only masking put off until the value is resolved sees this.
	u.RawQuery = "page=2&token=abc"

	assert.Equal(t, "https://example.com/?page=2&token=***", v.LogValue().String())
}

// slog.Value.Equal compares two LogValuers with ==, which panics for a type that can't be compared.
func TestValuesCompare(t *testing.T) {
	u, err := url.Parse("https://example.com/?page=1")
	require.NoError(t, err)

	m := urlmask.New("page")

	tests := []struct {
		name string
		a, b slog.LogValuer
		want bool
	}{
		{"the package's Value of one URL", urlmask.Value(u), urlmask.Value(u), true},
		{"one Masker's Value of one URL", m.Value(u), m.Value(u), true},
		{"a Masker listing no names", urlmask.New().Value(u), urlmask.Value(u), true},
		{"a Masker's Value and the package's", m.Value(u), urlmask.Value(u), false},
		{"two URLs", m.Value(u), m.Value(new(*u)), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NotPanics(t, func() {
				assert.Equal(t, tt.want, slog.AnyValue(tt.a).Equal(slog.AnyValue(tt.b)))
			})
		})
	}
}

func TestMaskerParam(t *testing.T) {
	m := urlmask.New("id")

	tests := []struct {
		name  string
		param string
		value string
		want  string
	}{
		{"a listed name", "id", "42", "42"},
		{"an unlisted name", "token", "8F3A1C", "***"},
		{"a listed name with an empty value", "id", "", ""},
		{"an unlisted name with an empty value", "token", "", "***"},
		{"another case", "ID", "42", "***"},
		{"a name that only decodes to a listed one", "i%64", "42", "***"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, m.Param(tt.param, tt.value))
		})
	}

	assert.Equal(t, "***", urlmask.Masker{}.Param("id", "42"), "the zero Masker")
}

func FuzzRaw(f *testing.F) {
	for _, s := range scenarios() {
		f.Add(s.in)
	}

	f.Fuzz(func(t *testing.T, s string) {
		masked := urlmask.Raw(s)

		// net/url doesn't always format a URL as something that parses back the same. A host-less path starting
		// with // comes out as "a:%2F/%20" from "A:/%2F ", which parses as opaque, or as "//%20" from "/%2F ",
		// which doesn't parse at all. A second pass may then mask more, never less, so stability is checked from
		// the second pass on, and the structural checks below skip output that doesn't parse back.
		twice := urlmask.Raw(masked)
		assert.Equal(t, twice, urlmask.Raw(twice), "idempotence")

		u, err := url.Parse(s)

		if err != nil || u.Opaque != "" {
			return
		}

		m, err := url.Parse(masked)
		if err != nil {
			return
		}

		assert.Empty(t, m.Fragment, "fragment")

		if password, ok := m.User.Password(); ok {
			assert.Equal(t, "xxxxx", password, "password")
		}

		assertMaskedEntries(t, m.RawQuery, "query entry")

		for segment := range strings.SplitSeq(m.EscapedPath(), "/") {
			if _, params, ok := strings.Cut(segment, ";"); ok {
				assertMaskedEntries(t, params, "path parameter")
			}
		}

		// What path parameters hold never shows, even in a path that isn't validly escaped, which the " makes this one:
		// net/url re-encodes it with each escaped / as a separator.
		path := cmp.Or(u.RawPath, u.EscapedPath())
		assert.Equal(
			t,
			urlmask.Raw(`https://example.com/"/`+blankParameters(path)),
			urlmask.Raw(`https://example.com/"/`+path),
			"path parameters that aren't validly escaped",
		)
	})
}

// blankParameters replaces what each path parameter in an escaped path holds, its value or a bare one whole, with x.
func blankParameters(path string) string {
	segments := strings.Split(path, "/")

	for i, segment := range segments {
		head, params, ok := strings.Cut(segment, ";")

		if !ok {
			continue
		}

		segments[i] = head + ";" + entryPattern.ReplaceAllStringFunc(params, func(entry string) string {
			if key, value, _ := strings.Cut(entry, "="); strings.Trim(value, "=") != "" {
				return key + "=x"
			}

			return "x"
		})
	}

	return strings.Join(segments, "/")
}

func FuzzMasker(f *testing.F) {
	for _, s := range scenarios() {
		for _, name := range []string{"a", "token", "jsessionid"} {
			f.Add(s.in, name)
		}
	}

	f.Add("https://example.com/cart;v=2;%76;tok?v&%76=3&V=4&v%zz=5&=6", "v")
	f.Add("https://example.com/cart;a+b=1;a%20b=2?a+b=3&a%20b=4", "a b")
	f.Add("https://example.com/cart;=1;tok?=2&tok", "")
	f.Add("https://example.com/cart?pa%zz=1&pa%zz", "pa%zz")
	f.Add("https://example.com/cart;token=ab&id=cd;id=1&id=2;tok&id=3;&id=4?token=ab&id=cd", "id")
	f.Add("https://example.com/café;id=1%2F2%3Btoken=3;token=ab%2Fcd", "id")

	f.Fuzz(func(t *testing.T, s, name string) {
		m := urlmask.New(name)

		assert.Equal(t, maskOthers(s, name, queryName), m.Query(s), "s as a raw query")

		masked := m.Raw(s)

		u, err := url.Parse(s)

		if err != nil || u.Opaque != "" {
			assert.Equal(t, urlmask.Raw(s), masked, "no entry to keep")

			return
		}

		// A list changes nothing but the entries it names, so masking those too gives what no list gives. Without a
		// host, net/url can format a path as something that parses back as a host or an opaque URL; see FuzzRaw. In a
		// path that isn't validly escaped, it prints an escaped / in a value that's shown as a separator.
		if u.Host != "" && (u.RawPath == "" || u.RawPath == u.EscapedPath()) {
			assert.Equal(t, urlmask.Raw(urlmask.Raw(s)), urlmask.Raw(masked), "the rest of the URL")
		}

		out, err := url.Parse(masked)
		if err != nil {
			return
		}

		// Nothing is left to mask in what comes out.
		assert.Equal(t, maskOthers(out.RawQuery, name, queryName), out.RawQuery, "query")

		for segment := range strings.SplitSeq(out.EscapedPath(), "/") {
			_, params, _ := strings.Cut(segment, ";")
			assert.Equal(t, maskOtherParameters(params, name), params, "path parameters")
		}
	})
}

// entryPattern matches one &- or ;-separated entry.
var entryPattern = regexp.MustCompile(`[^&;]+`)

// maskOthers masks each entry of s on its own, as without a list, leaving those whose name decode reads as name.
func maskOthers(s, name string, decode func(string) (string, error)) string {
	return entryPattern.ReplaceAllStringFunc(s, func(entry string) string {
		key, _, _ := strings.Cut(entry, "=")

		if got, err := decode(key); err == nil && got == name {
			return entry
		}

		return urlmask.Query(entry)
	})
}

// maskOtherParameters masks a path segment's parameters as maskOthers does, except that a name counts only before its
// parameter's first &.
func maskOtherParameters(s, name string) string {
	params := strings.Split(s, ";")

	for i, param := range params {
		first, _, _ := strings.Cut(param, "&")
		params[i] = maskOthers(first, name, url.PathUnescape) + urlmask.Query(param[len(first):])
	}

	return strings.Join(params, ";")
}

// queryName reads an entry's escaped name as net/http does, through url.ParseQuery.
func queryName(key string) (string, error) {
	values, err := url.ParseQuery(key + "=")

	for name := range values {
		return name, err
	}

	return "", err
}

// assertMaskedEntries checks that every &- or ;-separated entry of s is Masked or <key>=Masked.
func assertMaskedEntries(t *testing.T, s, what string) {
	t.Helper()

	for entry := range strings.FieldsFuncSeq(s, func(r rune) bool { return r == '&' || r == ';' }) {
		_, value, _ := strings.Cut(entry, "=")
		assert.True(t, entry == urlmask.Masked || value == urlmask.Masked, "%s %q", what, entry)
	}
}
