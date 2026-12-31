package httpclienttest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
)

// Fake answers, records and polices the requests of the clients sending through it. It's safe for concurrent use:
// clients may send from any goroutine, and a test may register answers while they do.
type Fake struct {
	t testing.TB

	// answers and allowed match requests by serving a copy of each through them; their handlers only fill in the
	// match carried on the copy's context.
	answers *http.ServeMux
	allowed *http.ServeMux

	mu         sync.Mutex
	negotiator *httpnegotiation.Negotiator
	records    []Record
}

// matchKey is the context key a request copy carries its *match under while a mux serves it.
type matchKey struct{}

// match is what a mux's handler found for a request copy: the pattern it was registered under and, for an answer,
// the answer.
type match struct {
	pattern string
	answer  Answer
}

// Handle answers requests matching pattern with a. pattern is a [net/http.ServeMux] pattern
// ("GET api.test/users/{id}"): an optional method, an optional host and a path, with wildcards a [Func] answer reads
// through [net/http.Request.PathValue]. The host is the one the request goes on the wire with, its Host or else its
// URL's host, without the port, and an empty path matches as "/", as it's sent. A request matching several patterns
// gets the most specific one's answer; a GET pattern answers HEAD requests too, without a body, and the query string
// takes no part. A pattern [net/http.ServeMux] rejects, one conflicting with a pattern already registered, one whose
// host has a port, which could never match, and a nil a each fail the test, naming the pattern.
func (f *Fake) Handle(pattern string, a Answer) {
	f.t.Helper()

	if a == nil {
		assert.Failf(f.t, "nil answer", "httpclienttest: registering pattern %q: nil answer", pattern)

		return
	}

	f.register(f.answers, pattern, a)
}

// AllowStray lets requests matching any of patterns, and no answer's pattern, through to the round tripper the fake
// wraps, unchanged, and records them. With no wrapped round tripper they're strays. patterns are [net/http.ServeMux]
// patterns, as for [Fake.Handle], matching hosts without their port, and fail the test the same way.
func (f *Fake) AllowStray(patterns ...string) {
	f.t.Helper()

	for _, p := range patterns {
		f.register(f.allowed, p, nil)
	}
}

// register adds pattern to mux, failing the test, naming the pattern, for one whose host has a port and on the panic
// ServeMux raises for an invalid or conflicting one.
func (f *Fake) register(mux *http.ServeMux, pattern string, a Answer) {
	f.t.Helper()

	if hasPort(pattern) {
		assert.Failf(f.t, "pattern host has a port", "httpclienttest: registering pattern %q: "+
			"patterns match hosts without their port, so a host with one never matches", pattern)

		return
	}

	defer func() {
		if r := recover(); r != nil {
			assert.Failf(f.t, "invalid pattern", "httpclienttest: registering pattern %q: %v", pattern, r)
		}
	}()

	mux.Handle(pattern, &matcher{match: match{pattern: pattern, answer: a}})
}

// hasPort reports whether pattern's host, between its optional method and its path, carries a port.
func hasPort(pattern string) bool {
	rest := pattern

	if i := strings.IndexAny(pattern, " \t"); i >= 0 {
		rest = strings.TrimLeft(pattern[i:], " \t")
	}

	host, _, _ := strings.Cut(rest, "/")
	_, _, err := net.SplitHostPort(host)

	return err == nil
}

// matcher is the handler every pattern is registered with: it hands its match to the request copy being matched.
type matcher struct {
	match match
}

// ServeHTTP fills in the match the request copy carries.
func (m *matcher) ServeHTTP(_ http.ResponseWriter, r *http.Request) {
	*r.Context().Value(matchKey{}).(*match) = m.match //nolint:errcheck,forcetypeassert // match always sets the key.
}

// Transport returns a round tripper that answers requests through the fake and sends allowed strays through next. A
// nil next makes every allowed stray a stray. Its CloseIdleConnections reaches next when next has one.
func (f *Fake) Transport(next http.RoundTripper) http.RoundTripper {
	return &transport{fake: f, next: next}
}

// transport is the round tripper Transport returns.
type transport struct {
	fake *Fake
	next http.RoundTripper
}

// RoundTrip records r, an empty method counting as GET, and answers it: by the most specific answer matching it, through next when it's an allowed
// stray, or by failing the test and returning ErrNotFaked.
func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	f := t.fake

	// net/http sends an empty method as GET, so it's matched, recorded and reported as one.
	if r.Method == "" {
		r = r.Clone(r.Context())
		r.Method = http.MethodGet
	}

	body, err := readBody(r)
	if err != nil {
		return nil, err
	}

	if (r.URL.Scheme != "http" && r.URL.Scheme != "https") || r.URL.Host == "" {
		f.record(r, body, "")

		return nil, f.stray(r, "its URL lacks an http or https scheme or a host, so no transport could send it", nil)
	}

	m, matched := f.match(f.answers, r, body)

	if m.answer == nil {
		m, _ = f.match(f.allowed, r, body)
	}

	f.record(r, body, m.pattern)

	switch {
	case m.answer != nil:
		// The caller's choice, so no test failure: the error a real transport returns.
		if ctxErr := r.Context().Err(); ctxErr != nil {
			return nil, ctxErr
		}

		resp, answerErr := m.answer.respond(f, matched, r)

		if errors.Is(answerErr, ErrSequenceExhausted) {
			return nil, f.stray(r, fmt.Sprintf("the sequence under %q has no answers left", m.pattern),
				ErrSequenceExhausted)
		}

		return resp, answerErr
	case m.pattern == "":
		return nil, f.stray(r, "no pattern matches it", nil)
	case t.next == nil:
		return nil, f.stray(r, fmt.Sprintf("strays are allowed under %q, but the fake wraps no transport", m.pattern),
			nil)
	}

	out := r.Clone(r.Context())
	setBody(out, body)

	return t.next.RoundTrip(out)
}

// CloseIdleConnections closes next's idle connections, when it can.
func (t *transport) CloseIdleConnections() {
	if c, ok := t.next.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// readBody reads r's body in full and closes it, as a transport would, returning nil for a request without one or
// with an empty one.
func readBody(r *http.Request) ([]byte, error) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, nil
	}

	defer r.Body.Close()

	b, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, fmt.Errorf("reading request body: %w", err)
	}

	if len(b) == 0 {
		return nil, nil
	}

	return b, nil
}

// setBody gives r a fresh Body, GetBody and ContentLength over b.
func setBody(r *http.Request, b []byte) {
	r.ContentLength = int64(len(b))
	r.GetBody = func() (io.ReadCloser, error) {
		return newBody(b), nil
	}
	r.Body = newBody(b)
}

// newBody returns a reader over b, or http.NoBody when b is empty.
func newBody(b []byte) io.ReadCloser {
	if len(b) == 0 {
		return http.NoBody
	}

	return io.NopCloser(bytes.NewReader(b))
}

// match serves a copy of r, with body, through mux and returns what its handler found, with the copy. The copy mirrors
// what goes on the wire: it keeps r's Host, or takes its URL's host when it has none, as net/http's transport chooses
// the host, and an empty path becomes "/", as the transport sends it. A path the mux would redirect, like one it has no
// pattern for, never reaches a handler and so finds nothing.
func (f *Fake) match(mux *http.ServeMux, r *http.Request, body []byte) (match, *http.Request) {
	var m match

	cp := r.Clone(context.WithValue(r.Context(), matchKey{}, &m))

	if cp.Host == "" {
		cp.Host = cp.URL.Host
	}

	if cp.URL.Path == "" {
		cp.URL.Path = "/"
	}

	setBody(cp, body)
	mux.ServeHTTP(httptest.NewRecorder(), cp)

	return m, cp
}

// stray fails the test for r, saying why, and returns the error its caller gets: ErrNotFaked, joined by cause when
// it isn't nil.
func (f *Fake) stray(r *http.Request, why string, cause error) error {
	assert.Failf(f.t, "stray request", "httpclienttest: stray request %s %s: %s", r.Method, r.URL, why)

	if cause != nil {
		return fmt.Errorf("%w: %w: %s %s", ErrNotFaked, cause, r.Method, r.URL)
	}

	return fmt.Errorf("%w: %s %s", ErrNotFaked, r.Method, r.URL)
}

// noAnswer fails the test for r, matched under the pattern matched carries, whose answer turned out nil or can't be
// sent, saying why, and returns the error its caller gets.
func (f *Fake) noAnswer(matched, r *http.Request, why string) error {
	assert.Failf(f.t, "no answer", "httpclienttest: %s %s matched %q, but %s", r.Method, r.URL, matched.Pattern, why)

	return fmt.Errorf("%w: %s %s", ErrNotFaked, r.Method, r.URL)
}

// codecs returns the fake's current negotiator.
func (f *Fake) codecs() *httpnegotiation.Negotiator {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.negotiator
}

// setCodecs replaces the fake's negotiator.
func (f *Fake) setCodecs(n *httpnegotiation.Negotiator) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.negotiator = n
}
