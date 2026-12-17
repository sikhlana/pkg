package httprestclient_test

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configloader"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httprestclient"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cfg  httprestclient.Config
		key  string
	}{
		{name: "base url only", cfg: httprestclient.Config{BaseURL: "https://api.test"}},
		{name: "no base_url", cfg: httprestclient.Config{}, key: "base_url"},
		{name: "relative base_url", cfg: httprestclient.Config{BaseURL: "/api"}, key: "base_url"},
		{
			name: "host and port without a scheme",
			cfg:  httprestclient.Config{BaseURL: "localhost:8080"},
			key:  "base_url",
		},
		{
			name: "dotted host without a scheme",
			cfg:  httprestclient.Config{BaseURL: "billing.internal:8080"},
			key:  "base_url",
		},
		{name: "ftp base_url", cfg: httprestclient.Config{BaseURL: "ftp://x"}, key: "base_url"},
		{name: "base_url with a query", cfg: httprestclient.Config{BaseURL: "https://a.test/v1?k=1"}, key: "base_url"},
		{
			name: "base_url with a fragment",
			cfg:  httprestclient.Config{BaseURL: "https://a.test/v1#top"},
			key:  "base_url",
		},
		{name: "http base_url with a path", cfg: httprestclient.Config{BaseURL: "http://localhost:8080/v1/"}},
		{
			name: "tls cert without a key",
			cfg: httprestclient.Config{
				Config: httpclient.Config{
					TLS: tlsconfig.ClientConfig{Enabled: true, Cert: fileURI[[]byte]("/etc/tls/client.crt")},
				},
				BaseURL: "https://api.test",
			},
			key: "tls",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := configvalidator.Validate(&tt.cfg)

			if tt.key == "" {
				require.NoError(t, err)

				return
			}

			violation, found := errors.AsType[*configvalidator.Error](err)
			require.True(t, found)
			assert.Equal(t, tt.key, violation.Key)
		})
	}
}

// app is an application config holding one REST client's section, as configloader loads it.
type app struct {
	Client httprestclient.Config `mapstructure:"client"`
}

// load loads an app from a YAML file holding contents.
func load(t *testing.T, contents string) (app, error) {
	t.Helper()

	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(contents), 0o600))

	return configloader.Load(configloader.Options[app]{
		Name:     "httprestclienttest",
		Filename: file,
		Logger:   slog.New(slog.DiscardHandler),
	})
}

func TestConfigOneBlockForBothLayers(t *testing.T) {
	t.Parallel()

	cfg, err := load(t, "client:\n  base_url: https://api.test/v1\n  proxy:\n    url: http://proxy.internal:3128\n")
	require.NoError(t, err)

	c := build(t, httprestclient.Spec{Config: cfg.Client})

	assert.Equal(t, "https://api.test/v1", c.BaseURL())

	transport, ok := c.Client().Transport.(*http.Transport)
	require.True(t, ok)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://api.test/v1/users", http.NoBody)
	require.NoError(t, err)

	proxy, err := transport.Proxy(req)
	require.NoError(t, err)
	require.NotNil(t, proxy)
	assert.Equal(t, "http://proxy.internal:3128", proxy.String())
}

func TestConfigLoadFailsWithoutABaseURL(t *testing.T) {
	t.Parallel()

	_, err := load(t, "client:\n  external: true\n")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "base_url")
}

func TestSettingsAreNotConfigKeys(t *testing.T) {
	t.Parallel()

	moved := []string{
		"retry_count: 2",
		"retry_wait_time: 1s",
		"retry_max_wait_time: 2s",
		"retry_allow_non_idempotent: true",
		"timeout: 5s",
		"max_idle_conns_per_host: 32",
	}

	for _, line := range moved {
		key, _, _ := strings.Cut(line, ":")

		t.Run(key, func(t *testing.T) {
			t.Parallel()

			_, err := load(t, "client:\n  base_url: https://api.test\n  "+line+"\n")
			require.ErrorIs(t, err, configloader.ErrUnknownKeys)
			assert.Contains(t, err.Error(), "client."+key)
		})
	}
}
