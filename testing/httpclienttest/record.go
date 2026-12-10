package httpclienttest

import (
	"bytes"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
)

// Record is one request a [Fake] handled, answered or stray, as the client sent it.
type Record struct {
	// Pattern is the pattern that matched the request: an answer's, a [Sequence]'s with no answers left included, or an
	// allowed stray's. Empty for a request no pattern matched.
	Pattern string

	// Method is the request's method, GET for one sent with an empty method, as net/http sends it.
	Method string

	// URL is the request's URL.
	URL *url.URL

	// Header is a copy of the request's header as the fake got it: with every client middleware's headers, but none the
	// transport beneath the fake adds.
	Header http.Header

	// Body is the request's whole body, nil for a request without one or with an empty one.
	Body []byte

	negotiator *httpnegotiation.Negotiator
}

// record appends r's Record, with body and the pattern that matched it.
func (f *Fake) record(r *http.Request, body []byte, pattern string) {
	u := *r.URL

	f.mu.Lock()
	defer f.mu.Unlock()

	f.records = append(f.records, Record{
		Pattern:    pattern,
		Method:     r.Method,
		URL:        &u,
		Header:     r.Header.Clone(),
		Body:       body,
		negotiator: f.negotiator,
	})
}

// Requests returns every request the fake has handled, in the order they were sent.
func (f *Fake) Requests() []Record {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.records)
}

// Matched returns the requests matched by pattern, exactly as it was registered, in the order they were sent.
func (f *Fake) Matched(pattern string) []Record {
	f.mu.Lock()
	defer f.mu.Unlock()

	var matched []Record

	for _, r := range f.records {
		if r.Pattern == pattern {
			matched = append(matched, r)
		}
	}

	return matched
}

// Decode decodes the record's body into target through the first of the fake's codecs claiming its Content-Type's
// media type that can decode into target. A missing or unclaimed content type, an empty body, claiming codecs that
// can't decode into target, and a body that doesn't decode each fail t, showing the content type and the body.
func (r Record) Decode(t testing.TB, target any) {
	t.Helper()

	contentType := r.Header.Get("Content-Type")
	require.NotEmptyf(t, contentType, "httpclienttest: %s %s: request has no content type (body %q)",
		r.Method, r.URL, r.Body)

	require.NotEmptyf(t, r.Body, "httpclienttest: %s %s: request had no body to decode (content type %q)",
		r.Method, r.URL, contentType)

	req, err := http.NewRequestWithContext(t.Context(), r.Method, r.URL.String(), bytes.NewReader(r.Body))
	require.NoErrorf(t, err, "httpclienttest: %s %s: rebuilding the request", r.Method, r.URL)

	req.Header = r.Header.Clone()

	claimed, err := r.negotiator.Bind(req, target)
	require.Truef(t, claimed, "httpclienttest: %s %s: no codec claims a %s body (body %q)",
		r.Method, r.URL, contentType, r.Body)
	require.NoErrorf(t, err, "httpclienttest: %s %s: decoding a %s body into %T (body %q)",
		r.Method, r.URL, contentType, target, r.Body)
}
