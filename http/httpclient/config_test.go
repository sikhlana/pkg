package httpclient_test

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/config/configloader"
	"github.com/sikhlana/pkg/config/configvalidator"
	"github.com/sikhlana/pkg/http/httpclient"
	"github.com/sikhlana/pkg/tls/tlsconfig"
)

func TestConfigZeroValuesUseTheDefaults(t *testing.T) {
	t.Parallel()

	c := build(t, httpclient.Config{}, nil)

	transport, isTransport := c.Transport.(*http.Transport)
	require.True(t, isTransport)

	assert.Equal(t, 30*time.Second, c.Timeout)
	assert.Equal(t, 30*time.Second, httpclient.DialTimeout(httpclient.Config{}))
	assert.Equal(t, 30*time.Second, httpclient.KeepAlive(httpclient.Config{}))
	assert.Equal(t, 10*time.Second, transport.TLSHandshakeTimeout)
	assert.Equal(t, 90*time.Second, transport.IdleConnTimeout)
	assert.Zero(t, transport.ResponseHeaderTimeout)
	assert.Equal(t, 100, transport.MaxIdleConns)
	assert.Zero(t, transport.MaxIdleConnsPerHost, "zero is net/http's 2")
	assert.Zero(t, transport.MaxConnsPerHost)
}

func TestConfigSetValuesWin(t *testing.T) {
	t.Parallel()

	cfg := httpclient.Config{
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

	c := build(t, cfg, nil)

	transport, isTransport := c.Transport.(*http.Transport)
	require.True(t, isTransport)

	assert.Equal(t, time.Minute, c.Timeout)
	assert.Equal(t, 2*time.Second, httpclient.DialTimeout(cfg))
	assert.Equal(t, 3*time.Second, httpclient.KeepAlive(cfg))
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
			name: "negative timeout",
			cfg:  httpclient.Config{Timeout: -time.Second},
			key:  "timeout",
		},
		{
			name: "negative dial_timeout",
			cfg:  httpclient.Config{DialTimeout: -time.Second},
			key:  "dial_timeout",
		},
		{
			name: "negative keep_alive",
			cfg:  httpclient.Config{KeepAlive: -time.Second},
			key:  "keep_alive",
		},
		{
			name: "negative tls_handshake_timeout",
			cfg:  httpclient.Config{TLSHandshakeTimeout: -time.Second},
			key:  "tls_handshake_timeout",
		},
		{
			name: "negative response_header_timeout",
			cfg:  httpclient.Config{ResponseHeaderTimeout: -time.Second},
			key:  "response_header_timeout",
		},
		{
			name: "negative idle_conn_timeout",
			cfg:  httpclient.Config{IdleConnTimeout: -time.Second},
			key:  "idle_conn_timeout",
		},
		{name: "negative max_idle_conns", cfg: httpclient.Config{MaxIdleConns: -1}, key: "max_idle_conns"},
		{
			name: "negative max_idle_conns_per_host",
			cfg:  httpclient.Config{MaxIdleConnsPerHost: -1},
			key:  "max_idle_conns_per_host",
		},
		{name: "negative max_conns_per_host", cfg: httpclient.Config{MaxConnsPerHost: -1}, key: "max_conns_per_host"},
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

// keys returns the config key of every *configvalidator.Error joined in err.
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

func TestConfigReportsEveryProblemAtOnce(t *testing.T) {
	t.Parallel()

	cfg := httpclient.Config{
		Timeout:         -time.Second,
		IdleConnTimeout: -time.Second,
		MaxIdleConns:    -1,
		TLS:             tlsconfig.ClientConfig{Enabled: true, Cert: fileURI[[]byte]("/etc/tls/client.crt")},
	}

	err := configvalidator.Validate(&cfg)

	require.ErrorIs(t, err, tlsconfig.ErrIncompleteKeyPair)
	assert.ElementsMatch(t, []string{"timeout", "idle_conn_timeout", "max_idle_conns", "tls"}, keys(t, err))

	_, err = httpclient.NewProvider(httpclient.ProviderParams{})(cfg)

	require.ErrorIs(t, err, tlsconfig.ErrIncompleteKeyPair)
	assert.ElementsMatch(t, []string{"timeout", "idle_conn_timeout", "max_idle_conns", "tls"}, keys(t, err))
}

func TestConfigInvalidFailsTheBuild(t *testing.T) {
	t.Parallel()

	_, err := httpclient.NewProvider(httpclient.ProviderParams{})(httpclient.Config{MaxConnsPerHost: -1})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "max_conns_per_host")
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

	cfg, err := load(t, "client:\n  timeout: 5s\n  max_idle_conns_per_host: 16\n"+
		"  proxy:\n    url: http://proxy.internal:3128\n    no_proxy: [\"10.0.0.0/8\", \".internal\"]\n")
	require.NoError(t, err)

	assert.Equal(t, 5*time.Second, cfg.Client.Timeout)
	assert.Equal(t, 16, cfg.Client.MaxIdleConnsPerHost)
	assert.Equal(t, []string{"10.0.0.0/8", ".internal"}, cfg.Client.Proxy.NoProxy)

	c := build(t, cfg.Client, nil)

	assert.Equal(t, "http://proxy.internal:3128", chooseProxy(t, c, "http://example.test/").String())
	assert.Nil(t, chooseProxy(t, c, "http://10.1.2.3/"))
	assert.Nil(t, chooseProxy(t, c, "http://api.internal/"))
}

func TestConfigLoadFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		contents string
		key      string
		want     error
	}{
		{
			name:     "negative timeout",
			contents: "client:\n  timeout: -5s\n",
			key:      "client.timeout",
		},
		{name: "negative max_idle_conns", contents: "client:\n  max_idle_conns: -1\n", key: "client.max_idle_conns"},
		{
			name:     "tls with a cert but no key",
			contents: "client:\n  tls:\n    enabled: true\n    cert: file:///etc/tls/client.crt\n",
			key:      "client.tls",
			want:     tlsconfig.ErrIncompleteKeyPair,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := load(t, tt.contents)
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
