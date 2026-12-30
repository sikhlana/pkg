package httprestclient_test

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"resty.dev/v3"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httprestclient"
)

// reply is one scripted answer of a backend. json is its body, or the status as text when empty.
type reply struct {
	status     int
	retryAfter string
	delay      time.Duration
	json       string
}

// backend is a server answering its script in order, repeating the last reply once it runs out, and recording when
// each request arrived and what it asked for.
type backend struct {
	srv    *httptest.Server
	script []reply

	mu       sync.Mutex
	arrivals []time.Time
	uris     []string
	methods  []string
}

// newBackend starts a backend on 127.0.0.1:0 answering statuses in order, and closes it at the end of the test.
func newBackend(t *testing.T, statuses ...int) *backend {
	t.Helper()

	script := make([]reply, len(statuses))

	for i, s := range statuses {
		script[i] = reply{status: s}
	}

	return newScripted(t, script...)
}

// newScripted starts a backend on 127.0.0.1:0 answering script in order, and closes it at the end of the test.
func newScripted(t *testing.T, script ...reply) *backend {
	t.Helper()

	b := &backend{script: script}
	b.srv = httptest.NewServer(http.HandlerFunc(b.serve))
	t.Cleanup(b.srv.Close)

	return b
}

func (b *backend) serve(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	n := len(b.arrivals)
	b.arrivals = append(b.arrivals, time.Now())
	b.uris = append(b.uris, r.URL.RequestURI())
	b.methods = append(b.methods, r.Method)
	b.mu.Unlock()

	rep := b.script[min(n, len(b.script)-1)]

	if rep.delay > 0 {
		select {
		case <-time.After(rep.delay):
		case <-r.Context().Done():
			return
		}
	}

	if rep.retryAfter != "" {
		w.Header().Set("Retry-After", rep.retryAfter)
	}

	body := strconv.Itoa(rep.status)

	if rep.json != "" {
		w.Header().Set("Content-Type", "application/json")

		body = rep.json
	}

	w.WriteHeader(rep.status)
	_, _ = w.Write([]byte(body))
}

// requests returns how many requests the backend received.
func (b *backend) requests() int {
	b.mu.Lock()
	defer b.mu.Unlock()

	return len(b.arrivals)
}

// received returns the request URI of every request the backend received.
func (b *backend) received() []string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return append([]string(nil), b.uris...)
}

// gap returns the time between the arrivals of request i and the one after it.
func (b *backend) gap(t *testing.T, i int) time.Duration {
	t.Helper()

	b.mu.Lock()
	defer b.mu.Unlock()

	require.Greater(t, len(b.arrivals), i+1)

	return b.arrivals[i+1].Sub(b.arrivals[i])
}

// fast returns a Spec for baseURL with retries retries and waits short enough for tests.
func fast(baseURL string, retries int) httprestclient.Spec {
	return httprestclient.Spec{
		Config:           httprestclient.Config{BaseURL: baseURL},
		RetryCount:       retries,
		RetryWaitTime:    time.Millisecond,
		RetryMaxWaitTime: 5 * time.Millisecond,
	}
}

// base returns a Spec for baseURL with nothing else set.
func base(baseURL string) httprestclient.Spec {
	return httprestclient.Spec{Config: httprestclient.Config{BaseURL: baseURL}}
}

// wrapped builds the *http.Client for spec through httpclient's Provider, from the httpclient config and settings it
// embeds.
func wrapped(t *testing.T, spec httprestclient.Spec) *http.Client {
	t.Helper()

	hc, err := httpclient.NewProvider(httpclient.ProviderParams{})(
		httpclient.Spec{Config: spec.Config.Config, Settings: spec.Settings.Settings},
	)
	require.NoError(t, err)

	return hc
}

// build builds a REST client for spec around a client httpclient's Provider builds from it.
func build(t *testing.T, spec httprestclient.Spec) *resty.Client {
	t.Helper()

	c, err := httprestclient.NewProvider(httprestclient.ProviderParams{})(spec, wrapped(t, spec))
	require.NoError(t, err)

	return c
}

// fileURI returns a value backed by path as a file: URI, as an operator would give it. path must be absolute.
func fileURI[T any](path string) configvalue.Value[T] {
	var v configvalue.Value[T]

	if err := v.UnmarshalText([]byte("file://" + path)); err != nil {
		panic(err)
	}

	return v
}
