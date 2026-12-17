package httpserver_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

func TestSettingsSetTimeoutsWin(t *testing.T) {
	t.Parallel()

	s := build(t, httpserver.Spec{
		Config:            httpserver.Config{Host: "127.0.0.1", ShutdownTimeout: 5 * time.Second},
		ReadTimeout:       time.Minute,
		ReadHeaderTimeout: 2 * time.Second,
		WriteTimeout:      3 * time.Second,
		IdleTimeout:       4 * time.Second,
		Handler:           ok,
	}, nil)
	srv := httpserver.HTTPServer(t.Context(), s)

	assert.Equal(t, time.Minute, srv.ReadTimeout)
	assert.Equal(t, 2*time.Second, srv.ReadHeaderTimeout)
	assert.Equal(t, 3*time.Second, srv.WriteTimeout)
	assert.Equal(t, 4*time.Second, srv.IdleTimeout)
	assert.Equal(t, 5*time.Second, httpserver.ShutdownTimeout(s))
}

func TestSettingsOneTimeoutLeavesTheOthersAtTheirDefaults(t *testing.T) {
	t.Parallel()

	s := build(t, httpserver.Spec{
		Config:       httpserver.Config{Host: "127.0.0.1"},
		WriteTimeout: time.Second,
		Handler:      ok,
	}, nil)
	srv := httpserver.HTTPServer(t.Context(), s)

	assert.Equal(t, time.Second, srv.WriteTimeout)
	assert.Equal(t, httpserver.DefaultReadTimeout, srv.ReadTimeout)
	assert.Equal(t, httpserver.DefaultReadHeaderTimeout, srv.ReadHeaderTimeout)
	assert.Equal(t, httpserver.DefaultIdleTimeout, srv.IdleTimeout)
}

func TestSettingsChecked(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		settings httpserver.Settings
		want     error
		key      string
	}{
		{name: "zero value", settings: httpserver.Settings{}},
		{
			name:     "negative read timeout",
			settings: httpserver.Settings{ReadTimeout: -time.Second},
			want:     httpserver.ErrNegativeTimeout,
			key:      "Settings.ReadTimeout",
		},
		{
			name:     "negative read header timeout",
			settings: httpserver.Settings{ReadHeaderTimeout: -time.Second},
			want:     httpserver.ErrNegativeTimeout,
			key:      "Settings.ReadHeaderTimeout",
		},
		{
			name:     "negative write timeout",
			settings: httpserver.Settings{WriteTimeout: -time.Second},
			want:     httpserver.ErrNegativeTimeout,
			key:      "Settings.WriteTimeout",
		},
		{
			name:     "negative idle timeout",
			settings: httpserver.Settings{IdleTimeout: -time.Second},
			want:     httpserver.ErrNegativeTimeout,
			key:      "Settings.IdleTimeout",
		},
		{
			name:     "negative drain delay",
			settings: httpserver.Settings{DrainDelay: -time.Second},
			want:     httpserver.ErrNegativeDrainDelay,
			key:      "Settings.DrainDelay",
		},
		{
			name:     "negative tls reload interval",
			settings: httpserver.Settings{TLSReloadInterval: -time.Second},
			want:     tlsconfig.ErrNegativeReloadInterval,
			key:      "Settings.TLSReloadInterval",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := httpserver.NewProvider(httpserver.ProviderParams{})(httpserver.Spec{
				Config:   httpserver.Config{Host: "127.0.0.1"},
				Settings: tt.settings,
				Handler:  ok,
			})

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

func TestValidatingASpecKeepsTheConfigsChecks(t *testing.T) {
	t.Parallel()

	spec := httpserver.Spec{Config: httpserver.Config{ShutdownTimeout: -time.Second}, Handler: ok}

	err := configvalidator.Validate(&spec)
	require.ErrorIs(t, err, httpserver.ErrNegativeTimeout)
	assert.ErrorContains(t, err, "shutdown_timeout")
}

func TestProviderReportsEveryProblemInTheSettings(t *testing.T) {
	t.Parallel()

	_, err := httpserver.NewProvider(httpserver.ProviderParams{})(httpserver.Spec{
		Config:      httpserver.Config{Host: "127.0.0.1"},
		ReadTimeout: -time.Second, DrainDelay: -time.Second,
		Handler: ok,
	})

	require.ErrorIs(t, err, httpserver.ErrNegativeTimeout)
	require.ErrorIs(t, err, httpserver.ErrNegativeDrainDelay)

	violations, found := errors.AsType[configvalidator.Errors](err)
	require.True(t, found)

	var keys []string

	for _, v := range violations {
		violation, isViolation := errors.AsType[*configvalidator.Error](v)
		require.True(t, isViolation)

		keys = append(keys, violation.Key)
	}

	assert.ElementsMatch(t, []string{"Settings.ReadTimeout", "Settings.DrainDelay"}, keys)
}

func TestSettingsUnencryptedHTTP2ServesPriorKnowledgeHTTP2(t *testing.T) {
	t.Parallel()

	s := listening(t, httpserver.Spec{UnencryptedHTTP2: true, Handler: answerProto})

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	proto, err := protoOf(t.Context(), priorKnowledge(), s.Addr())
	require.NoError(t, err)
	assert.Equal(t, "HTTP/2.0", proto)

	_, body := get(t, s.Addr())
	assert.Equal(t, "HTTP/1.1", body, "HTTP/1.1 is still served")

	cancel()
	require.NoError(t, waitFor(t, done))
}

func TestSettingsUnencryptedHTTP2ChangesNothingOverTLS(t *testing.T) {
	t.Parallel()

	ca := newAuthority(t)
	s := tlsServer(t, ca.issue(t, t.TempDir()), nil, httpserver.Settings{UnencryptedHTTP2: true})

	assert.Nil(t, httpserver.HTTPServer(t.Context(), s).Protocols, "net/http's default protocols")
	assert.Equal(t, "h2", handshake(t, s.Addr(), ca.clientConfig("h2", "http/1.1")).NegotiatedProtocol)
	assert.Equal(t, "http/1.1", handshake(t, s.Addr(), ca.clientConfig("http/1.1")).NegotiatedProtocol)
}
