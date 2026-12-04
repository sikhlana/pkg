package httprestclient_test

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/config/configloader"
	"github.com/sikhlana/pkg/config/configvalidator"
	"github.com/sikhlana/pkg/http/httpclient"
	"github.com/sikhlana/pkg/http/httprestclient"
	"github.com/sikhlana/pkg/tls/tlsconfig"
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
			name: "negative retry_count",
			cfg:  httprestclient.Config{BaseURL: "https://api.test", RetryCount: -1},
			key:  "retry_count",
		},
		{
			name: "negative retry_wait_time",
			cfg:  httprestclient.Config{BaseURL: "https://api.test", RetryWaitTime: -time.Second},
			key:  "retry_wait_time",
		},
		{
			name: "maximum below the wait",
			cfg: httprestclient.Config{
				BaseURL:          "https://api.test",
				RetryWaitTime:    time.Second,
				RetryMaxWaitTime: 500 * time.Millisecond,
			},
			key: "retry_max_wait_time",
		},
		{
			name: "zero maximum beside a 3s wait",
			cfg:  httprestclient.Config{BaseURL: "https://api.test", RetryCount: 2, RetryWaitTime: 3 * time.Second},
		},
		{
			name: "negative embedded timeout",
			cfg: httprestclient.Config{
				Config:  httpclient.Config{Timeout: -time.Second},
				BaseURL: "https://api.test",
			},
			key: "timeout",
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

func TestConfigResolvesTheWaits(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		wait     time.Duration
		max      time.Duration
		wantWait time.Duration
		wantMax  time.Duration
	}{
		{name: "both zero", wantWait: 100 * time.Millisecond, wantMax: 2 * time.Second},
		{
			name:     "default wait",
			wait:     100 * time.Millisecond,
			wantWait: 100 * time.Millisecond,
			wantMax:  2 * time.Second,
		},
		{
			name:     "wait above the default maximum",
			wait:     3 * time.Second,
			wantWait: 3 * time.Second,
			wantMax:  3 * time.Second,
		},
		{name: "maximum set", max: time.Second, wantWait: 100 * time.Millisecond, wantMax: time.Second},
		{
			name:     "maximum below the default wait",
			max:      50 * time.Millisecond,
			wantWait: 50 * time.Millisecond,
			wantMax:  50 * time.Millisecond,
		},
		{
			name:     "both set",
			wait:     10 * time.Millisecond,
			max:      50 * time.Millisecond,
			wantWait: 10 * time.Millisecond,
			wantMax:  50 * time.Millisecond,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := httprestclient.Config{RetryWaitTime: tt.wait, RetryMaxWaitTime: tt.max}

			assert.Equal(t, tt.wantWait, httprestclient.RetryWaitTime(cfg))
			assert.Equal(t, tt.wantMax, httprestclient.RetryMaxWaitTime(cfg))
		})
	}
}

// keys returns the config key of every *configvalidator.Error joined in err, in order.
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

	cfg := httprestclient.Config{
		Timeout:    -time.Second,
		TLS:        tlsconfig.ClientConfig{Enabled: true, Cert: fileURI[[]byte]("/etc/tls/client.crt")},
		RetryCount: -1,
	}

	err := configvalidator.Validate(&cfg)

	require.ErrorIs(t, err, tlsconfig.ErrIncompleteKeyPair)
	assert.Equal(t, []string{"timeout", "base_url", "retry_count", "tls"}, keys(t, err))

	_, err = httprestclient.NewProvider(httprestclient.ProviderParams{})(cfg, nil)

	require.ErrorIs(t, err, tlsconfig.ErrIncompleteKeyPair)
	assert.Equal(t, []string{"timeout", "base_url", "retry_count", "tls"}, keys(t, err))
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

	cfg, err := load(t, "client:\n  base_url: https://api.test/v1\n  retry_count: 2\n  timeout: 5s\n")
	require.NoError(t, err)

	c := build(t, cfg.Client)

	assert.Equal(t, "https://api.test/v1", c.BaseURL())
	assert.Equal(t, 2, c.RetryCount())
	assert.Equal(t, 5*time.Second, c.Client().Timeout)
}

func TestConfigLoadFailsWithoutABaseURL(t *testing.T) {
	t.Parallel()

	_, err := load(t, "client:\n  timeout: 5s\n")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "base_url")
}
