package httpserver_test

import (
	"errors"
	"io/fs"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

func TestProviderFails(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	pair := newAuthority(t).issue(t, dir)

	tests := []struct {
		name     string
		cfg      httpserver.Config
		settings httpserver.Settings
		handler  http.Handler
		want     error
		key      string
	}{
		{
			name:    "nil handler",
			cfg:     httpserver.Config{Host: "127.0.0.1"},
			handler: nil,
			want:    httpserver.ErrNilHandler,
		},
		{
			name:    "nil pointer handler",
			cfg:     httpserver.Config{Host: "127.0.0.1"},
			handler: (*pointerHandler)(nil),
			want:    httpserver.ErrNilHandler,
		},
		{
			name:    "nil func handler",
			cfg:     httpserver.Config{Host: "127.0.0.1"},
			handler: http.HandlerFunc(nil),
			want:    httpserver.ErrNilHandler,
		},
		{
			name:    "invalid config",
			cfg:     httpserver.Config{Host: "127.0.0.1", ShutdownTimeout: -time.Second},
			handler: ok,
			want:    httpserver.ErrNegativeTimeout,
		},
		{
			name: "missing key file",
			cfg: httpserver.Config{
				Host: "127.0.0.1",
				TLS: tlsconfig.ServerConfig{
					Enabled: true,
					Cert:    fileURI(pair.CertFile),
					Key:     fileURI(filepath.Join(dir, "missing.key")),
				},
			},
			handler: ok,
			want:    fs.ErrNotExist,
		},
		{
			name:     "negative drain delay",
			cfg:      httpserver.Config{Host: "127.0.0.1"},
			settings: httpserver.Settings{DrainDelay: -time.Second},
			handler:  ok,
			want:     httpserver.ErrNegativeDrainDelay,
			key:      "Settings.DrainDelay",
		},
		{
			name:     "negative read timeout",
			cfg:      httpserver.Config{Host: "127.0.0.1"},
			settings: httpserver.Settings{ReadTimeout: -time.Second},
			handler:  ok,
			want:     httpserver.ErrNegativeTimeout,
			key:      "Settings.ReadTimeout",
		},
		{
			name:     "negative tls reload interval",
			cfg:      httpserver.Config{Host: "127.0.0.1"},
			settings: httpserver.Settings{TLSReloadInterval: -time.Second},
			handler:  ok,
			want:     tlsconfig.ErrNegativeReloadInterval,
			key:      "Settings.TLSReloadInterval",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s, err := httpserver.NewProvider(httpserver.ProviderParams{})(httpserver.Spec{
				Config:   tt.cfg,
				Settings: tt.settings,
				Handler:  tt.handler,
			})

			require.ErrorIs(t, err, tt.want)
			assert.Nil(t, s)

			if tt.key != "" {
				violation, found := errors.AsType[*configvalidator.Error](err)
				require.True(t, found)
				assert.Equal(t, tt.key, violation.Key)
			}
		})
	}
}
