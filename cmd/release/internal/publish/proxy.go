package publish

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"go.uber.org/fx"
	"golang.org/x/mod/module"
	"resty.dev/v3"

	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httprestclient"
)

//go:generate mockgen -typed -destination=mock_announcer_test.go -package=publish_test . Announcer

// Announcer announces new module versions.
type Announcer interface {
	// Announce requests version, such as v0.4.0, of the module at path, so it resolves straight away.
	Announce(ctx context.Context, path, version string) error
}

// DefaultProxyURL is the public Go module proxy.
const DefaultProxyURL = "https://proxy.golang.org"

// DefaultProxyTimeout bounds one announcement, retries included, and with them the proxy fetching the version from
// GitHub.
const DefaultProxyTimeout = 30 * time.Second

// ProxyClientName is the httprestclient client [Proxy] sends through, which [ProxyClient] declares.
const ProxyClientName = "proxy"

// ProxyConfig is the proxy config section.
type ProxyConfig struct {
	// BaseURL is the module proxy's base URL, such as [DefaultProxyURL].
	BaseURL string `mapstructure:"base_url" validate:"required"`
}

// ProxySpecParams is what [NewProxySpec] takes from the graph.
type ProxySpecParams struct {
	fx.In

	Config ProxyConfig
}

// NewProxySpec returns the proxy client's Spec: the proxy section's base URL, and up to two retries of a refused
// connection, a timed-out attempt, a 429 or a 5xx, each attempt bounded on its own.
func NewProxySpec(p ProxySpecParams) httprestclient.Spec {
	return httprestclient.Spec{
		Config: httprestclient.Config{BaseURL: p.Config.BaseURL},
		Settings: httprestclient.Settings{
			Settings:      httpclient.Settings{Timeout: 10 * time.Second},
			RetryCount:    2,
			RetryWaitTime: 500 * time.Millisecond,
		},
	}
}

// ProxyClient declares the httprestclient client named [ProxyClientName], built from [NewProxySpec].
func ProxyClient() fx.Option {
	return httprestclient.ProvideClient(ProxyClientName, NewProxySpec)
}

// Proxy announces new versions to a Go module proxy by requesting them, so they resolve, and reach the checksum
// database and pkg.go.dev, straight away.
type Proxy struct {
	// Client sends the request under its base URL, the proxy's, retrying as its Spec says.
	Client *resty.Client
	// Timeout bounds one announcement, retries and their waits included. Zero means DefaultProxyTimeout.
	Timeout time.Duration
}

// Announce requests version, such as v0.4.0, of the module at path, giving up after the timeout.
func (p Proxy) Announce(ctx context.Context, path, version string) error {
	ctx, cancel := context.WithTimeout(ctx, p.timeout())
	defer cancel()

	escapedPath, err := module.EscapePath(path)
	if err != nil {
		return fmt.Errorf("escaping module path %s: %w", path, err)
	}

	escapedVersion, err := module.EscapeVersion(version)
	if err != nil {
		return fmt.Errorf("escaping version %s: %w", version, err)
	}

	resp, err := p.Client.R().SetContext(ctx).Get(escapedPath + "/@v/" + escapedVersion + ".info")
	if err != nil {
		return fmt.Errorf("requesting %s@%s from the module proxy: %w", path, version, err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode() != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))

		return fmt.Errorf("requesting %s@%s from the module proxy: %w %s: %s",
			path, version, ErrProxyStatus, resp.Status(), strings.TrimSpace(string(body)))
	}

	return nil
}

func (p Proxy) timeout() time.Duration {
	if p.Timeout == 0 {
		return DefaultProxyTimeout
	}

	return p.Timeout
}
