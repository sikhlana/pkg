package httpserver_test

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
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpserver/clientip"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

func TestConfigZeroTimeoutsUseTheDefaults(t *testing.T) {
	t.Parallel()

	s := build(t, httpserver.Config{Host: "127.0.0.1"}, ok, nil)
	srv := httpserver.HTTPServer(t.Context(), s)

	assert.Equal(t, 5*time.Second, srv.ReadTimeout)
	assert.Equal(t, 5*time.Second, srv.ReadHeaderTimeout)
	assert.Equal(t, 10*time.Second, srv.WriteTimeout)
	assert.Equal(t, 60*time.Second, srv.IdleTimeout)
	assert.Equal(t, 10*time.Second, httpserver.ShutdownTimeout(s))
}

func TestConfigSetTimeoutsWin(t *testing.T) {
	t.Parallel()

	s := build(t, httpserver.Config{
		Host:              "127.0.0.1",
		ReadTimeout:       time.Minute,
		ReadHeaderTimeout: 2 * time.Second,
		WriteTimeout:      3 * time.Second,
		IdleTimeout:       4 * time.Second,
		ShutdownTimeout:   5 * time.Second,
	}, ok, nil)
	srv := httpserver.HTTPServer(t.Context(), s)

	assert.Equal(t, time.Minute, srv.ReadTimeout)
	assert.Equal(t, 2*time.Second, srv.ReadHeaderTimeout)
	assert.Equal(t, 3*time.Second, srv.WriteTimeout)
	assert.Equal(t, 4*time.Second, srv.IdleTimeout)
	assert.Equal(t, 5*time.Second, httpserver.ShutdownTimeout(s))
}

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cfg  httpserver.Config
		want error
		key  string
	}{
		{name: "zero value", cfg: httpserver.Config{}},
		{name: "host and port", cfg: httpserver.Config{Host: "127.0.0.1", Port: 8080}},
		{
			name: "negative read_timeout",
			cfg:  httpserver.Config{Port: 8080, ReadTimeout: -time.Second},
			want: httpserver.ErrNegativeTimeout,
			key:  "read_timeout",
		},
		{
			name: "negative read_header_timeout",
			cfg:  httpserver.Config{Port: 8080, ReadHeaderTimeout: -time.Second},
			want: httpserver.ErrNegativeTimeout,
			key:  "read_header_timeout",
		},
		{
			name: "negative write_timeout",
			cfg:  httpserver.Config{Port: 8080, WriteTimeout: -time.Second},
			want: httpserver.ErrNegativeTimeout,
			key:  "write_timeout",
		},
		{
			name: "negative idle_timeout",
			cfg:  httpserver.Config{Port: 8080, IdleTimeout: -time.Second},
			want: httpserver.ErrNegativeTimeout,
			key:  "idle_timeout",
		},
		{
			name: "negative shutdown_timeout",
			cfg:  httpserver.Config{Port: 8080, ShutdownTimeout: -time.Second},
			want: httpserver.ErrNegativeTimeout,
			key:  "shutdown_timeout",
		},
		{
			name: "tls without a key file",
			cfg: httpserver.Config{
				Port: 8443,
				TLS:  tlsconfig.ServerConfig{Enabled: true, Cert: fileURI("/etc/tls/server.crt")},
			},
			want: tlsconfig.ErrMissingKeyPair,
			key:  "tls",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.cfg.Validate()

			if tt.want == nil {
				require.NoError(t, err)

				return
			}

			require.ErrorIs(t, err, tt.want)

			violation, found := errors.AsType[*configvalidator.Error](err)
			require.True(t, found)
			assert.Equal(t, tt.key, violation.Key)
		})
	}
}

func TestConfigValidateReportsEveryNegativeTimeout(t *testing.T) {
	t.Parallel()

	err := httpserver.Config{
		Port:            8080,
		ReadTimeout:     -time.Second,
		ShutdownTimeout: -time.Second,
	}.Validate()

	require.ErrorIs(t, err, httpserver.ErrNegativeTimeout)
	assert.Contains(t, err.Error(), "read_timeout")
	assert.Contains(t, err.Error(), "shutdown_timeout")
}

// app is an application config holding one server's section, as configloader loads it.
type app struct {
	HTTP httpserver.Config `mapstructure:"http"`
}

// load loads an app from a YAML file holding contents.
func load(t *testing.T, contents string) (app, error) {
	t.Helper()

	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(contents), 0o600))

	return configloader.Load(configloader.Options[app]{
		Name:     "httpservertest",
		Filename: file,
		Logger:   slog.New(slog.DiscardHandler),
	})
}

func TestConfigLoadsThroughConfigloader(t *testing.T) {
	t.Parallel()

	cfg, err := load(t, "http:\n  host: 127.0.0.1\n  port: 8080\n  shutdown_timeout: 30s\n  tls:\n    enabled: false\n")
	require.NoError(t, err)

	assert.Equal(t, httpserver.Config{Host: "127.0.0.1", Port: 8080, ShutdownTimeout: 30 * time.Second}, cfg.HTTP)
}

func TestConfigLoadFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		contents string
		key      string
		want     error
	}{
		{name: "malformed host", contents: "http:\n  host: \"foo bar\"\n", key: "http.host"},
		{name: "host with a port", contents: "http:\n  host: \"localhost:80\"\n", key: "http.host"},
		{name: "port too large", contents: "http:\n  port: 65536\n", key: "http.port"},
		{name: "negative port", contents: "http:\n  port: -1\n", key: "http.port"},
		{
			name:     "negative shutdown_timeout",
			contents: "http:\n  shutdown_timeout: -1s\n",
			key:      "http.shutdown_timeout",
			want:     httpserver.ErrNegativeTimeout,
		},
		{
			name:     "tls without a key file",
			contents: "http:\n  tls:\n    enabled: true\n    cert: file:///etc/tls/server.crt\n",
			key:      "http.tls",
			want:     tlsconfig.ErrMissingKeyPair,
		},
		{
			name:     "a malformed additional trusted proxy",
			contents: "http:\n  trusted_proxies:\n    additional: [\"10.0.0.0/8\", \"proxy.internal\"]\n",
			key:      "http.trusted_proxies.additional[1]",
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

func TestConfigTrustsNothingByDefault(t *testing.T) {
	t.Parallel()

	cfg, err := load(t, "http:\n  host: 127.0.0.1\n")
	require.NoError(t, err)

	assert.Zero(t, cfg.HTTP.TrustedProxies)

	s := build(t, cfg.HTTP, answerClientIP, nil)

	assert.Equal(t, "127.0.0.1", through(t, s, "127.0.0.1:51000", "203.0.113.7"))
}

func TestConfigLoadsTrustedProxies(t *testing.T) {
	t.Parallel()

	cfg, err := load(t, "http:\n  trusted_proxies:\n    cloudflare: true\n    loopback: true\n    link_local: true\n"+
		"    private: true\n    additional: [\"198.51.100.0/24\", \"2001:db8::1\"]\n")
	require.NoError(t, err)

	assert.Equal(t, clientip.TrustedProxies{
		Cloudflare: true,
		Loopback:   true,
		LinkLocal:  true,
		Private:    true,
		Additional: []string{"198.51.100.0/24", "2001:db8::1"},
	}, cfg.HTTP.TrustedProxies)
}

func TestConfigReportsTrustedProxiesWithTheOtherFieldProblems(t *testing.T) {
	t.Parallel()

	cfg := httpserver.Config{Port: 65536, TrustedProxies: clientip.TrustedProxies{Additional: []string{"nope"}}}

	violations, found := errors.AsType[configvalidator.Errors](configvalidator.Validate(&cfg))
	require.True(t, found)

	var keys []string

	for _, v := range violations {
		violation, isViolation := errors.AsType[*configvalidator.Error](v)
		require.True(t, isViolation)

		keys = append(keys, violation.Key)
	}

	assert.ElementsMatch(t, []string{"port", "trusted_proxies.additional[0]"}, keys)
}

// apiConfig is a module's own config embedding a server's, as the README's fx example does.
type apiConfig struct {
	httpserver.Config `mapstructure:",squash"`

	MaxUploadSize int64 `mapstructure:"max_upload_size" validate:"gte=0"`
}

// loadAPI loads an apiConfig under api from a YAML file holding contents.
func loadAPI(t *testing.T, contents string) (apiConfig, error) {
	t.Helper()

	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(contents), 0o600))

	type root struct {
		API apiConfig `mapstructure:"api"`
	}

	cfg, err := configloader.Load(configloader.Options[root]{
		Name:     "httpservertest",
		Filename: file,
		Logger:   slog.New(slog.DiscardHandler),
	})

	return cfg.API, err
}

func TestSquashedConfigLoads(t *testing.T) {
	t.Parallel()

	cfg, err := loadAPI(t, "api:\n  port: 8443\n  shutdown_timeout: 20s\n  max_upload_size: 1024\n")
	require.NoError(t, err)

	assert.Equal(t, apiConfig{
		Port: 8443, ShutdownTimeout: 20 * time.Second,
		MaxUploadSize: 1024,
	}, cfg)
}

func TestSquashedConfigValidates(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		contents string
		key      string
	}{
		{name: "the server's Validate", contents: "api:\n  shutdown_timeout: -1s\n", key: "api.shutdown_timeout"},
		{name: "the server's tags", contents: "api:\n  port: 65536\n", key: "api.port"},
		{name: "the module's own tags", contents: "api:\n  max_upload_size: -1\n", key: "api.max_upload_size"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := loadAPI(t, tt.contents)

			violation, found := errors.AsType[*configvalidator.Error](err)
			require.True(t, found, "got %v", err)
			assert.Equal(t, tt.key, violation.Key)
		})
	}
}

// errStorage is what storageConfig's Validate reports.
var errStorage = errors.New("storage is broken")

// storageConfig is a section with its own Validate method, beside a squashed server config.
type storageConfig struct {
	Bucket string `mapstructure:"bucket"`
}

func (s storageConfig) Validate() error {
	if s.Bucket == "broken" {
		return errStorage
	}

	return nil
}

// storedAPIConfig squashes a server's config beside another Validator, so it checks both itself.
type storedAPIConfig struct {
	httpserver.Config `mapstructure:",squash"`

	Storage storageConfig `mapstructure:"storage"`
}

func (c storedAPIConfig) Validate() error {
	return errors.Join(
		configvalidator.ValidateField(&c, &c.Config),
		configvalidator.ValidateField(&c, &c.Storage),
	)
}

func TestSquashedConfigWithItsOwnValidate(t *testing.T) {
	t.Parallel()

	type root struct {
		API storedAPIConfig `mapstructure:"api"`
	}

	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(
		t,
		os.WriteFile(file, []byte("api:\n  shutdown_timeout: -1s\n  storage:\n    bucket: broken\n"), 0o600),
	)

	_, err := configloader.Load(configloader.Options[root]{
		Name:     "httpservertest",
		Filename: file,
		Logger:   slog.New(slog.DiscardHandler),
	})

	var keys []string

	violations, found := errors.AsType[configvalidator.Errors](err)
	require.True(t, found, "got %v", err)

	for _, v := range violations {
		violation, isViolation := errors.AsType[*configvalidator.Error](v)
		require.True(t, isViolation)

		keys = append(keys, violation.Key)
	}

	assert.ElementsMatch(t, []string{"api.shutdown_timeout", "api.storage"}, keys)
	require.ErrorIs(t, err, httpserver.ErrNegativeTimeout)
	require.ErrorIs(t, err, errStorage)
}

func TestTLSKeysLoadFromTheEnvironment(t *testing.T) {
	ca := newAuthority(t)
	pair := ca.issue(t, t.TempDir())

	t.Setenv("HTTPSERVERTEST_HTTP_TLS_ENABLED", "true")
	t.Setenv("HTTPSERVERTEST_HTTP_TLS_CERT", "file://"+pair.CertFile)
	t.Setenv("HTTPSERVERTEST_HTTP_TLS_KEY", "file://"+pair.KeyFile)

	cfg, err := load(t, "http:\n  host: 127.0.0.1\n")
	require.NoError(t, err)

	s := serveTLS(t, cfg.HTTP, nil)

	assert.Equal(t, pair.Cert.SerialNumber, servedSerial(t, s.Addr(), ca))
}

func TestLoadingReadsNoTLSFiles(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cert, key := filepath.Join(dir, "missing.crt"), filepath.Join(dir, "missing.key")

	cfg, err := load(t, "http:\n  tls:\n    enabled: true\n    cert: file://"+cert+"\n    key: file://"+key+"\n")
	require.NoError(t, err)

	_, err = httpserver.NewProvider(httpserver.ProviderParams{})(cfg.HTTP, http.NotFoundHandler())
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.Contains(t, err.Error(), cert)
	assert.Contains(t, err.Error(), key)
}

func TestRemovedTLSKeysAreUnknown(t *testing.T) {
	t.Parallel()

	removed := []string{"reload_interval: 1m", "cert_file: /a.crt", "key_file: /a.key", "client_ca_file: /ca.pem"}

	for _, key := range removed {
		_, err := load(t, "http:\n  tls:\n    "+key+"\n")
		require.ErrorIs(t, err, configloader.ErrUnknownKeys, key)

		name, _, _ := strings.Cut(key, ":")
		assert.Contains(t, err.Error(), "http.tls."+name)
	}
}

func TestDrainDelayIsNotAConfigKey(t *testing.T) {
	t.Parallel()

	_, err := load(t, "http:\n  drain_delay: 5s\n")
	require.ErrorIs(t, err, configloader.ErrUnknownKeys)
	assert.Contains(t, err.Error(), "http.drain_delay")
}

func TestUnencryptedHTTP2IsNotAConfigKey(t *testing.T) {
	t.Parallel()

	_, err := load(t, "http:\n  unencrypted_http2: true\n")
	require.ErrorIs(t, err, configloader.ErrUnknownKeys)
	assert.Contains(t, err.Error(), "http.unencrypted_http2")
}
