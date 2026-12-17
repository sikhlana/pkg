package httpclient_test

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configloader"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

func TestSpecZeroValuesUseTheDefaults(t *testing.T) {
	t.Parallel()

	c := build(t, httpclient.Spec{}, nil)

	transport, isTransport := c.Transport.(*http.Transport)
	require.True(t, isTransport)

	assert.Equal(t, 30*time.Second, c.Timeout)
	assert.Equal(t, 30*time.Second, httpclient.DialTimeout(httpclient.Settings{}))
	assert.Equal(t, 30*time.Second, httpclient.KeepAlive(httpclient.Settings{}))
	assert.Equal(t, 10*time.Second, transport.TLSHandshakeTimeout)
	assert.Equal(t, 90*time.Second, transport.IdleConnTimeout)
	assert.Zero(t, transport.ResponseHeaderTimeout)
	assert.Equal(t, 100, transport.MaxIdleConns)
	assert.Zero(t, transport.MaxIdleConnsPerHost, "zero is net/http's 2")
	assert.Zero(t, transport.MaxConnsPerHost)
}

func TestSettingsSetValuesWin(t *testing.T) {
	t.Parallel()

	s := httpclient.Settings{
		Timeout:               time.Minute,
		DialTimeout:           2 * time.Second,
		KeepAlive:             3 * time.Second,
		TLSHandshakeTimeout:   4 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		IdleConnTimeout:       6 * time.Second,
		MaxIdleConns:          7,
		MaxIdleConnsPerHost:   8,
		MaxConnsPerHost:       9,
	}

	c := build(t, httpclient.Spec{Settings: s}, nil)

	transport, isTransport := c.Transport.(*http.Transport)
	require.True(t, isTransport)

	assert.Equal(t, time.Minute, c.Timeout)
	assert.Equal(t, 2*time.Second, httpclient.DialTimeout(s))
	assert.Equal(t, 3*time.Second, httpclient.KeepAlive(s))
	assert.Equal(t, 4*time.Second, transport.TLSHandshakeTimeout)
	assert.Equal(t, 5*time.Second, transport.ResponseHeaderTimeout)
	assert.Equal(t, 6*time.Second, transport.IdleConnTimeout)
	assert.Equal(t, 7, transport.MaxIdleConns)
	assert.Equal(t, 8, transport.MaxIdleConnsPerHost)
	assert.Equal(t, 9, transport.MaxConnsPerHost)
}

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cfg  httpclient.Config
		want error
		key  string
	}{
		{name: "zero value", cfg: httpclient.Config{}},
		{
			name: "tls with a cert but no key",
			cfg: httpclient.Config{
				TLS: tlsconfig.ClientConfig{Enabled: true, Cert: fileURI[[]byte]("/etc/tls/client.crt")},
			},
			want: tlsconfig.ErrIncompleteKeyPair,
			key:  "tls",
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

			require.Error(t, err)

			if tt.want != nil {
				require.ErrorIs(t, err, tt.want)
			}

			violation, found := errors.AsType[*configvalidator.Error](err)
			require.True(t, found)
			assert.Equal(t, tt.key, violation.Key)
		})
	}
}

func TestSettingsNegativeFailTheBuild(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		settings httpclient.Settings
		key      string
	}{
		{name: "negative timeout", settings: httpclient.Settings{Timeout: -time.Second}, key: "Settings.Timeout"},
		{
			name:     "negative dial timeout",
			settings: httpclient.Settings{DialTimeout: -time.Second},
			key:      "Settings.DialTimeout",
		},
		{
			name:     "negative keep-alive",
			settings: httpclient.Settings{KeepAlive: -time.Second},
			key:      "Settings.KeepAlive",
		},
		{
			name:     "negative tls handshake timeout",
			settings: httpclient.Settings{TLSHandshakeTimeout: -time.Second},
			key:      "Settings.TLSHandshakeTimeout",
		},
		{
			name:     "negative response header timeout",
			settings: httpclient.Settings{ResponseHeaderTimeout: -time.Second},
			key:      "Settings.ResponseHeaderTimeout",
		},
		{
			name:     "negative idle connection timeout",
			settings: httpclient.Settings{IdleConnTimeout: -time.Second},
			key:      "Settings.IdleConnTimeout",
		},
		{
			name:     "negative idle connections",
			settings: httpclient.Settings{MaxIdleConns: -1},
			key:      "Settings.MaxIdleConns",
		},
		{
			name:     "negative idle connections per host",
			settings: httpclient.Settings{MaxIdleConnsPerHost: -1},
			key:      "Settings.MaxIdleConnsPerHost",
		},
		{
			name:     "negative connections per host",
			settings: httpclient.Settings{MaxConnsPerHost: -1},
			key:      "Settings.MaxConnsPerHost",
		},
		{
			name:     "negative reload interval",
			settings: httpclient.Settings{ReloadInterval: -time.Second},
			key:      "Settings.ReloadInterval",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := httpclient.NewProvider(httpclient.ProviderParams{})(httpclient.Spec{Settings: tt.settings})

			require.Error(t, err)
			assert.Equal(t, []string{tt.key}, keys(t, err))
		})
	}
}

// keys returns the key of every *configvalidator.Error joined in err.
func keys(t *testing.T, err error) []string {
	t.Helper()

	errs, found := errors.AsType[configvalidator.Errors](err)
	require.True(t, found)

	var got []string

	for _, e := range errs {
		violation, isViolation := errors.AsType[*configvalidator.Error](e)
		require.True(t, isViolation)

		got = append(got, violation.Key)
	}

	return got
}

func TestSpecReportsEveryProblemAtOnce(t *testing.T) {
	t.Parallel()

	spec := httpclient.Spec{
		Config: httpclient.Config{
			TLS: tlsconfig.ClientConfig{Enabled: true, Cert: fileURI[[]byte]("/etc/tls/client.crt")},
		},
		Timeout: -time.Second, IdleConnTimeout: -time.Second, MaxIdleConns: -1,
	}

	_, err := httpclient.NewProvider(httpclient.ProviderParams{})(spec)

	require.ErrorIs(t, err, tlsconfig.ErrIncompleteKeyPair)
	assert.ElementsMatch(t,
		[]string{"tls", "Settings.Timeout", "Settings.IdleConnTimeout", "Settings.MaxIdleConns"},
		keys(t, err),
	)
}

// app is an application config holding one client's section, as configloader loads it.
type app struct {
	Client httpclient.Config `mapstructure:"client"`
}

// load loads an app from a YAML file holding contents.
func load(t *testing.T, contents string) (app, error) {
	t.Helper()

	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(contents), 0o600))

	return configloader.Load(configloader.Options[app]{
		Name:     "httpclienttest",
		Filename: file,
		Logger:   slog.New(slog.DiscardHandler),
	})
}

func TestConfigLoadsThroughConfigloader(t *testing.T) {
	t.Parallel()

	cfg, err := load(t, "client:\n  external: true\n"+
		"  proxy:\n    url: http://proxy.internal:3128\n    no_proxy: [\"10.0.0.0/8\", \".internal\"]\n")
	require.NoError(t, err)

	assert.True(t, cfg.Client.External)
	assert.Equal(t, []string{"10.0.0.0/8", ".internal"}, cfg.Client.Proxy.NoProxy)

	c := build(t, httpclient.Spec{Config: cfg.Client}, nil)

	assert.Equal(t, "http://proxy.internal:3128", chooseProxy(t, c, "http://example.test/").String())
	assert.Nil(t, chooseProxy(t, c, "http://10.1.2.3/"))
	assert.Nil(t, chooseProxy(t, c, "http://api.internal/"))
}

func TestConfigLoadFailsOnATLSProblem(t *testing.T) {
	t.Parallel()

	_, err := load(t, "client:\n  tls:\n    enabled: true\n    cert: file:///etc/tls/client.crt\n")
	require.ErrorIs(t, err, tlsconfig.ErrIncompleteKeyPair)

	violation, found := errors.AsType[*configvalidator.Error](err)
	require.True(t, found)
	assert.Equal(t, "client.tls", violation.Key)
}

func TestSettingsAreNotConfigKeys(t *testing.T) {
	t.Parallel()

	moved := []string{
		"timeout: 5s",
		"dial_timeout: 5s",
		"keep_alive: 5s",
		"tls_handshake_timeout: 5s",
		"response_header_timeout: 5s",
		"idle_conn_timeout: 5s",
		"max_idle_conns: 16",
		"max_idle_conns_per_host: 16",
		"max_conns_per_host: 16",
		"reload_interval: 1m",
	}

	for _, line := range moved {
		key, _, _ := strings.Cut(line, ":")

		t.Run(key, func(t *testing.T) {
			t.Parallel()

			_, err := load(t, "client:\n  "+line+"\n")
			require.ErrorIs(t, err, configloader.ErrUnknownKeys)
			assert.Contains(t, err.Error(), "client."+key)
		})
	}
}
