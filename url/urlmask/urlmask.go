// Package urlmask turns a URL into a string that is safe to log. It masks query values, path parameter values and
// passwords, and drops the fragment, while keeping the scheme, host, path and query keys to debug with. A Masker also
// keeps the values of the names it's told are safe to show.
package urlmask

import (
	"log/slog"
	"net/url"
	"strings"
)

// Masked is the placeholder that replaces each query value, path parameter value and bare entry, and the part after
// the scheme of an opaque URL.
const Masked = "***"

// Masker masks as the package's functions do, except that it keeps each query entry and path parameter whose name is
// listed as safe to show. The zero Masker lists none. A Masker is immutable and safe for concurrent use.
type Masker struct {
	// show is behind a pointer, nil when no name is listed, so that a Masker can be compared: slog.Value.Equal compares
	// what Value returns with ==, which panics on a map.
	show *names
}

// names is a set of names.
type names map[string]struct{}

// has reports whether name is in the set.
func (n names) has(name string) bool {
	_, ok := n[name]

	return ok
}

// New returns a Masker that keeps the entries named in show. A name is listed as a server reads it, unescaped, and
// matches exactly, case included. An entry whose name can't be unescaped matches none, so it's masked.
func New(show ...string) Masker {
	if len(show) == 0 {
		return Masker{}
	}

	listed := make(names, len(show))

	for _, name := range show {
		listed[name] = struct{}{}
	}

	return Masker{show: &listed}
}

// URL returns u as a string that is safe to log. Every query value and path parameter value becomes Masked, and a
// query entry or path parameter with no value becomes Masked whole. Both & and ; separate entries. A password becomes
// xxxxx, the placeholder url.URL.Redacted writes, and the fragment is dropped. An opaque URL becomes its scheme
// followed by :***, and a nil URL becomes "".
//
// The host, port and username, query keys, path parameter names and the rest of each path segment are passed through
// as written, escaped form included, and the scheme comes out lowercase. A secret placed in one of them isn't masked.
// Only a literal ; starts path parameters: an escaped one, %3B, is data under RFC 3986 and is passed through with the
// rest of its segment.
//
// u is never modified.
func URL(u *url.URL) string {
	return Masker{}.URL(u)
}

// Raw parses s as a URL, such as a Referer or Location header, and masks it as URL does. An empty string returns "",
// and a string that can't be parsed returns Masked rather than being echoed.
func Raw(s string) string {
	return Masker{}.Raw(s)
}

// Query masks a raw query, without its leading ?, as URL masks a URL's query: each value becomes Masked, an entry
// with no value becomes Masked whole, and keys, separators and empty entries are kept as written.
func Query(rawQuery string) string {
	return Masker{}.Query(rawQuery)
}

// Value returns an slog.LogValuer that resolves to URL(u). The masking happens when a handler handles the record,
// so a record the logger drops costs nothing. Value keeps u rather than a copy, so u shouldn't change between
// logging and handling, which an asynchronous handler can delay. Log it with slog.Any.
func Value(u *url.URL) slog.LogValuer {
	return Masker{}.Value(u)
}

// URL masks u as the package's [URL] does, except that a query entry or path parameter whose name is listed stays
// exactly as written, even one with no value. In a path, that ends at the parameter's first &: what follows it, up to
// the next ;, is masked whatever its name, since a server reads it as part of the value.
func (m Masker) URL(u *url.URL) string {
	if u == nil {
		return ""
	}

	if u.Opaque != "" {
		return u.Scheme + ":" + Masked
	}

	c := *u

	if c.RawQuery != "" {
		c.RawQuery = m.Query(c.RawQuery)
	}

	// String prints a path that isn't validly escaped by escaping its decoded form, in which an escaped / has become a
	// separator and splits the value it's in. So that path is masked as it's written first, and then as it's printed,
	// which an empty RawPath keeps the same even when masking removed what wasn't validly escaped.
	if c.RawPath != "" && c.RawPath != c.EscapedPath() {
		if path, err := url.PathUnescape(c.RawPath); err == nil && path == c.Path {
			m.maskPath(&c, c.RawPath)
			c.RawPath = ""
		}
	}

	m.maskPath(&c, c.EscapedPath())

	c.Fragment, c.RawFragment = "", ""

	return c.Redacted()
}

// Raw masks the URL string s as the package's [Raw] does, keeping what [Masker.URL] keeps.
func (m Masker) Raw(s string) string {
	if s == "" {
		return ""
	}

	u, err := url.Parse(s)
	if err != nil {
		return Masked
	}

	return m.URL(u)
}

// Query masks a raw query, without its leading ?, as the package's [Query] does, keeping what [Masker.URL] keeps.
func (m Masker) Query(rawQuery string) string {
	return m.entries(rawQuery, url.QueryUnescape)
}

// Value returns an slog.LogValuer that resolves to m.URL(u) when a handler handles the record. It keeps u rather than
// a copy, as the package's [Value] does.
func (m Masker) Value(u *url.URL) slog.LogValuer {
	return value{masker: m, u: u}
}

// Param masks a parameter held as a name and a value, such as a route's path value. It returns value when name is
// listed, and Masked when it isn't, even for an empty value. name is compared as it is, without unescaping.
func (m Masker) Param(name, value string) string {
	if m.show != nil && m.show.has(name) {
		return value
	}

	return Masked
}

type value struct {
	masker Masker
	u      *url.URL
}

func (v value) LogValue() slog.Value {
	return slog.StringValue(v.masker.URL(v.u))
}

// unescaper decodes an entry's name as a server would. A query and a path differ: a + is a space only in a query.
type unescaper func(string) (string, error)

// entries masks each &- or ;-separated entry of s whose name isn't listed, keeping the separators and empty entries.
func (m Masker) entries(s string, unescape unescaper) string {
	var b strings.Builder

	// Each entry grows by at most len(Masked)-1 bytes: a one-byte value or bare entry becomes Masked.
	b.Grow(len(s) + (strings.Count(s, "&")+strings.Count(s, ";")+1)*(len(Masked)-1))

	for {
		i := strings.IndexAny(s, "&;")

		if i < 0 {
			m.writeEntry(&b, s, unescape)

			return b.String()
		}

		m.writeEntry(&b, s[:i], unescape)
		b.WriteByte(s[i])

		s = s[i+1:]
	}
}

// writeEntry writes entry as it is when its name is listed, and with its value masked otherwise. An entry with no value
// is often a token itself, so it's masked whole unless it equals a listed name.
func (m Masker) writeEntry(b *strings.Builder, entry string, unescape unescaper) {
	if entry == "" {
		return
	}

	key, value, ok := strings.Cut(entry, "=")

	if m.lists(key, unescape) {
		b.WriteString(entry)

		return
	}

	if !ok || strings.Trim(value, "=") == "" {
		b.WriteString(Masked)

		return
	}

	b.WriteString(key)
	b.WriteString("=" + Masked)
}

// lists reports whether key, as written in a URL, unescapes to a listed name.
func (m Masker) lists(key string, unescape unescaper) bool {
	if m.show == nil {
		return false
	}

	name, err := unescape(key)

	return err == nil && m.show.has(name)
}

// maskPath replaces c's path with escaped, an escaped form of it, with its parameters masked.
func (m Masker) maskPath(c *url.URL, escaped string) {
	if !strings.Contains(escaped, ";") {
		return
	}

	segments := strings.Split(escaped, "/")

	for i, segment := range segments {
		if head, params, ok := strings.Cut(segment, ";"); ok {
			segments[i] = head + ";" + m.parameters(params)
		}
	}

	masked := strings.Join(segments, "/")

	path, err := url.PathUnescape(masked)
	if err != nil {
		// Unreachable: masking only replaces whole values, never part of a %XX escape. It fails closed all the same.
		path, masked = Masked, Masked
	}

	c.Path, c.RawPath = path, masked
}

// parameters masks a path segment's ;-separated parameters. A listed name counts only up to its parameter's first &.
func (m Masker) parameters(s string) string {
	params := strings.Split(s, ";")

	for i, param := range params {
		first, _, _ := strings.Cut(param, "&")
		params[i] = m.entries(first, url.PathUnescape) + Masker{}.entries(param[len(first):], url.PathUnescape)
	}

	return strings.Join(params, ";")
}
