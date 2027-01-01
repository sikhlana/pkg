package httpclient

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/http/httpproxy"

	"go.saifmahmud.name/pkg/config/configvalue"
)

// roundTripper is a client's transport beneath its instrumentation. http.Client closes idle connections only through
// a transport that can.
type roundTripper interface {
	http.RoundTripper
	CloseIdleConnections()
}

// proxy is a parsed proxy URL and the hosts that bypass it. Every reload parses a new one, so a pointer to it tells one
// rotation from the next.
type proxy struct {
	choose func(reqURL *url.URL) (*url.URL, error)
}

// forRequest is the Transport.Proxy func that sends requests through p.
func (p *proxy) forRequest(req *http.Request) (*url.URL, error) {
	return p.choose(req.URL)
}

// withProxy returns t sending its requests through the proxy cfg names, or through none when it names none. A
// file-backed URL is re-read at most once per interval, by a rotatingTransport that starts from t; any other never
// changes, so t itself is returned.
func withProxy(
	t *http.Transport,
	cfg ProxyConfig,
	logger *slog.Logger,
	interval time.Duration,
) (roundTripper, error) {
	if !cfg.URL.IsSet() {
		return t, nil
	}

	noProxy := strings.Join(cfg.NoProxy, ",")

	// No Describe: the only thing worth naming is the URL, and it may carry credentials.
	proxies, err := configvalue.Open(
		func(contents [][]byte) (*proxy, error) { return parseProxy(contents[0], noProxy) },
		configvalue.Options[*proxy]{Name: "proxy url", Logger: logger, Interval: interval},
		cfg.URL,
	)
	if err != nil {
		return nil, err
	}

	p := proxies.Get(context.Background())

	t.Proxy = p.forRequest

	if _, file := cfg.URL.Path(); !file {
		return t, nil
	}

	r := &rotatingTransport{proxies: proxies}

	r.current.Store(&route{proxy: p, transport: t})

	return r, nil
}

// parseProxy returns the proxy for the URL in text, with trailing \r and \n removed, bypassing noProxy. It returns
// ErrInvalidProxyURL alone, never url's error, which quotes the text and so any credentials in it.
func parseProxy(text []byte, noProxy string) (*proxy, error) {
	u, err := url.Parse(string(bytes.TrimRight(text, "\r\n")))

	// Hostname, since Host is ":3128" for a URL with a port alone, which net/http would dial on this machine.
	if err != nil || u.Hostname() == "" {
		return nil, ErrInvalidProxyURL
	}

	switch u.Scheme {
	case "http", "https", "socks5":
	default:
		return nil, ErrInvalidProxyURL
	}

	cfg := httpproxy.Config{HTTPProxy: u.String(), HTTPSProxy: u.String(), NoProxy: noProxy}

	return &proxy{choose: cfg.ProxyFunc()}, nil
}

// rotatingTransport sends requests through a proxy whose URL rotates, on a transport of its own for each URL.
// Transport.Proxy can't follow a rotation by itself: net/http looks for an open HTTP/2 connection to the target before
// asking for the proxy, so while one made through the old proxy is open, it's never asked.
type rotatingTransport struct {
	proxies *configvalue.Reloader[*proxy]
	current atomic.Pointer[route]

	// mu serialises replacing current.
	mu sync.Mutex
}

// route is a proxy and the transport whose connections are all made through it.
type route struct {
	proxy     *proxy
	transport *http.Transport
}

// RoundTrip sends req through the current proxy, checking its file first when that's due.
func (t *rotatingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.transport(req.Context()).RoundTrip(req)
}

// CloseIdleConnections closes the idle connections made through the current proxy. Those made through an earlier one
// were closed when it was replaced, or close once they've been idle for IdleConnTimeout.
func (t *rotatingTransport) CloseIdleConnections() {
	t.current.Load().transport.CloseIdleConnections()
}

// transport returns the transport for the current proxy, replacing the last one when the proxy has rotated. Requests
// in flight on the last one finish there.
func (t *rotatingTransport) transport(ctx context.Context) *http.Transport {
	if r := t.current.Load(); r.proxy == t.proxies.Get(ctx) {
		return r.transport
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	// Both are read again under the lock: another request may have replaced the transport, perhaps for a later proxy
	// than the one just read.
	last, p := t.current.Load(), t.proxies.Get(ctx)

	if last.proxy == p {
		return last.transport
	}

	next := last.transport.Clone()

	next.Proxy = p.forRequest

	t.current.Store(&route{proxy: p, transport: next})
	last.transport.CloseIdleConnections()

	return next
}
