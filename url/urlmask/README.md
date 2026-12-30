# urlmask

Turns a URL into a string that's safe to log. Query and path parameter values, passwords and fragments are masked or dropped, while the scheme, host, path and query keys survive to debug with.

## Configuration

None. There's nothing for an operator to set. Everything is masked by default, and the names whose values are safe to show are the developer's to list, in code, with `New`.

## Exported Members

| Name | Description |
|------|-------------|
| Masked | The placeholder, \*\*\*, that replaces each query value, path parameter value and bare entry, and everything after the scheme of an opaque URL. |
| URL | Returns a url.URL as a string that's safe to log. A nil URL returns an empty string. Never modifies the URL it's given. |
| Raw | Parses a URL string, such as a Referer or Location header, and masks it as URL does. An empty string returns an empty string, and a string that can't be parsed returns Masked. |
| Query | Masks a raw query, without its leading ?, as URL masks a URL's query. |
| Value | Returns an slog.LogValuer that resolves to URL of the given URL when a handler handles the record, so a dropped record costs no masking. |
| Masker | Masks as the functions do, except that it keeps the query entries and path parameters whose names are listed as safe to show. The zero Masker lists none, so it masks exactly as the functions do. Immutable and safe for concurrent use. |
| New | Returns a Masker that keeps the entries with the given names. A name is written unescaped and matches exactly, case included. |
| Masker.URL | Masks a url.URL as URL does. An entry whose name is listed stays exactly as written, even with no value. |
| Masker.Raw | Parses a URL string and masks it as Raw does, keeping what Masker.URL keeps. |
| Masker.Query | Masks a raw query, without its leading ?, as Query does, keeping what Masker.URL keeps. |
| Masker.Value | Returns an slog.LogValuer that resolves to Masker.URL of the given URL when a handler handles the record. |
| Masker.Param | Masks a parameter held as a name and a value, such as a route's path value. Returns the value when the name is listed, and Masked when it isn't, even for an empty value. |

## Usage

### Standalone

Mask a request's URL with `URL`, and a URL that arrives as a string, such as a header, with `Raw`:

```go
logger.Info("request",
	slog.String("url", urlmask.URL(r.URL)),
	slog.String("referer", urlmask.Raw(r.Referer())),
)
```

To mask only when the record is actually handled, log `Value` with `slog.Any`. A debug record that the logger drops then never masks:

```go
logger.Debug("calling upstream", slog.Any("url", urlmask.Value(req.URL)))
```

`Value` keeps the URL it's given rather than a copy, so don't change the URL between logging it and the handler handling the record. A request's URL doesn't change.

When some values are safe to log and useful to debug with, such as a page number, list their names with `New`. The `Masker` it returns has the same methods as the package has functions, and masks everything it isn't told about:

```go
masker := urlmask.New("page", "lang")

masker.Raw("https://example.com/search?page=2&token=abc&lang=en")
// https://example.com/search?page=2&token=***&lang=en
```

Listing what's safe, rather than what's secret, means a name nobody thought of shows up as `***` instead of leaking. One list covers query entries and path parameters alike, so list a name only when its value is safe wherever it appears. Names compare after unescaping, as a server reads them, and exactly, case included: `page` also matches `pa%67e`, but not `Page`, and in a query, `a b` matches `a+b`. An entry whose name can't be unescaped is always masked. A listed entry is kept as written, even with no value, since one that equals a listed name isn't a token.

In a path, a listed name shows its parameter only up to the first `&`. A server reads what follows as part of the value, but it may be another parameter written with the wrong separator, so it's masked until the next `;`, whatever its name: with `id` listed, `/cart;id=1&token=abc` becomes `/cart;id=1&token=***`.

A route's path values arrive already split into a name and a value, so mask each with `Param`, by the same list:

```go
slog.String("id", masker.Param("id", r.PathValue("id")))
```

What each part of a URL becomes when its name isn't listed:

| Part | Before | After |
|------|--------|-------|
| Query value | ?token=abc&page=2 | ?token=\*\*\*&page=\*\*\* |
| Bare query entry | ?eyJhbGci.payload.sig&lang=en | ?\*\*\*&lang=\*\*\* |
| Empty query value | ?token= | ?\*\*\* |
| Semicolon separator | ?s3cr3t;a=1 | ?\*\*\*;a=\*\*\* |
| Path parameter | /cart;jsessionid=8F3A1C/items | /cart;jsessionid=\*\*\*/items |
| Path parameter holding an ampersand | /cart;token=ab&id=cd | /cart;token=\*\*\*&id=\*\*\* |
| Path that isn't validly escaped | /café;token=ab%2Fcd | /caf%C3%A9;token=\*\*\* |
| Password | https://alice:hunter2@host | https://alice:xxxxx@host |
| Fragment | /cb#access_token=SECRET | /cb |
| Opaque URL | mailto:alice@example.com | mailto:\*\*\* |
| Unparseable string | https://app example.com/?t=1 | \*\*\* |
| Scheme, host and port | HTTPS://Example.com:8443 | https://Example.com:8443 |
| Path segment | /reset/8F3A1C | /reset/8F3A1C |
| Escaped semicolon | /a%3Bjsessionid=8F3A1C | /a%3Bjsessionid=8F3A1C |
| Query key | ?sk_live_abc=1 | ?sk_live_abc=\*\*\* |

Both `&` and `;` separate query entries, so a token in front of a `;` can't end up inside a key. They separate a path segment's parameters too. An entry with no value, or a value of only `=` characters, is masked whole, key included, since it's often a token itself. Keys stay in their order, repeated keys are kept and nothing is unescaped or re-escaped, so the query keeps its shape. Passwords become `xxxxx`, the placeholder `url.URL.Redacted` writes, since net/url escapes `*` in user information.

Masking doesn't cover query keys, path parameter names, path segments outside their parameters, usernames or hosts. They're logged as written, so a secret placed in one of them, such as a reset token in the path, isn't masked. Only a literal `;` starts path parameters: an escaped one, `%3B`, is data under RFC 3986, so `/a%3Bjsessionid=8F3A1C` is logged as written. Don't rely on `urlmask` for those.

### With fx

`urlmask` has no Module: it holds no state and needs no wiring. A module that logs URLs calls it directly, with its injected logger:

```go
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	c.logger.Debug("sending request",
		slog.String("method", req.Method),
		slog.Any("url", urlmask.Value(req.URL)),
	)

	return c.http.Do(req)
}
```
