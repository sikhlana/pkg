package httpclient

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/http/httpproxy"

	"github.com/sikhlana/pkg/config/configvalue"
)

// proxyFunc chooses the proxy for a request's URL, nil for none.
type proxyFunc func(reqURL *url.URL) (*url.URL, error)

// openProxy returns the Transport.Proxy func for cfg, which re-reads a file-backed URL at most once per interval, or
// nil when no URL is set, for direct connections.
func openProxy(
	cfg ProxyConfig,
	logger *slog.Logger,
	interval time.Duration,
) (func(*http.Request) (*url.URL, error), error) {
	if !cfg.URL.IsSet() {
		return nil, nil //nolint:nilnil // a nil Transport.Proxy connects directly
	}

	noProxy := strings.Join(cfg.NoProxy, ",")

	// No Describe: the only thing worth naming is the URL, and it may carry credentials.
	r, err := configvalue.Open(
		func(contents [][]byte) (proxyFunc, error) { return parseProxy(contents[0], noProxy) },
		configvalue.Options[proxyFunc]{Name: "proxy url", Logger: logger, Interval: interval},
		cfg.URL,
	)
	if err != nil {
		return nil, err
	}

	return func(req *http.Request) (*url.URL, error) {
		return r.Get(req.Context())(req.URL)
	}, nil
}

// parseProxy returns the proxy func for the URL in text, with trailing \r and \n removed, bypassing noProxy. It returns
// ErrInvalidProxyURL alone, never url's error, which quotes the text and so any credentials in it.
func parseProxy(text []byte, noProxy string) (proxyFunc, error) {
	u, err := url.Parse(string(bytes.TrimRight(text, "\r\n")))

	if err != nil || u.Host == "" {
		return nil, ErrInvalidProxyURL
	}

	switch u.Scheme {
	case "http", "https", "socks5":
	default:
		return nil, ErrInvalidProxyURL
	}

	cfg := httpproxy.Config{HTTPProxy: u.String(), HTTPSProxy: u.String(), NoProxy: noProxy}

	return cfg.ProxyFunc(), nil
}
