// Adapted from Laravel Go's pagination package, go.laravel.com v0.2.0 (commit 1e08ef38b3d1), under its MIT licence:
//
// Copyright (c) Laravel Holdings Inc.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated
// documentation files (the "Software"), to deal in the Software without restriction, including without limitation the
// rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to
// permit persons to whom the Software is furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all copies or substantial portions of
// the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE
// WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR
// OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package httppagination

import (
	"net/url"
	"slices"
	"strings"
)

// links builds a listing's page links as query-only relative references, which resolve against the URL the client
// requested, path included, so they survive a proxy or mount that strips a prefix. Each keeps the request's other
// query parameters in their order, empty values too, with the page or cursor parameter appended last.
type links struct {
	name string

	// query is the request's other parameters, encoded, followed by & when there are any.
	query string
}

// newLinks returns the links for the request URL u, whose page or cursor parameter is name. Each key keeps its
// values together, at its first position in the request; a pair that doesn't decode is left out.
func newLinks(u *url.URL, name string) links {
	values := u.Query()

	var (
		keys  []string
		query strings.Builder
	)

	for pair := range strings.SplitSeq(u.RawQuery, "&") {
		raw, _, _ := strings.Cut(pair, "=")

		key, err := url.QueryUnescape(raw)

		if err != nil || key == name || values[key] == nil || slices.Contains(keys, key) {
			continue
		}

		keys = append(keys, key)
	}

	for _, key := range keys {
		for _, v := range values[key] {
			query.WriteString(url.QueryEscape(key) + "=" + url.QueryEscape(v) + "&")
		}
	}

	return links{name: name, query: query.String()}
}

// url returns the reference to the page whose parameter holds value.
func (l links) url(value string) string {
	return "?" + l.query + url.QueryEscape(l.name) + "=" + url.QueryEscape(value)
}
