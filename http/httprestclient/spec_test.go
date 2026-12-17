package httprestclient_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httprestclient"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// keys returns the key of every *configvalidator.Error joined in err, in order.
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

func TestSettingsChecks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		settings httprestclient.Settings
		key      string
	}{
		{name: "zero settings"},
		{name: "negative retry count", settings: httprestclient.Settings{RetryCount: -1}, key: "Settings.RetryCount"},
		{
			name:     "negative retry wait",
			settings: httprestclient.Settings{RetryWaitTime: -time.Second},
			key:      "Settings.RetryWaitTime",
		},
		{
			name:     "maximum below the wait",
			settings: httprestclient.Settings{RetryWaitTime: time.Second, RetryMaxWaitTime: 500 * time.Millisecond},
			key:      "Settings.RetryMaxWaitTime",
		},
		{
			name:     "zero maximum beside a 3s wait",
			settings: httprestclient.Settings{RetryCount: 2, RetryWaitTime: 3 * time.Second},
		},
		{
			name:     "negative embedded timeout",
			settings: httprestclient.Settings{Settings: httpclient.Settings{Timeout: -time.Second}},
			key:      "Settings.Timeout",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			spec := base("https://api.test")
			spec.Settings = tt.settings

			_, err := httprestclient.NewProvider(
				httprestclient.ProviderParams{},
			)(
				spec,
				wrapped(t, base("https://a.test")),
			)

			if tt.key == "" {
				require.NoError(t, err)

				return
			}

			assert.Equal(t, []string{tt.key}, keys(t, err))
		})
	}
}

func TestSettingsResolveTheWaits(t *testing.T) {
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

			s := httprestclient.Settings{RetryWaitTime: tt.wait, RetryMaxWaitTime: tt.max}

			assert.Equal(t, tt.wantWait, httprestclient.RetryWaitTime(s))
			assert.Equal(t, tt.wantMax, httprestclient.RetryMaxWaitTime(s))
		})
	}
}

func TestSpecReportsEveryProblemAtOnce(t *testing.T) {
	t.Parallel()

	spec := httprestclient.Spec{
		Config: httprestclient.Config{
			Config: httpclient.Config{
				TLS: tlsconfig.ClientConfig{Enabled: true, Cert: fileURI[[]byte]("/etc/tls/client.crt")},
			},
		},
		Settings: httprestclient.Settings{
			Settings:   httpclient.Settings{Timeout: -time.Second},
			RetryCount: -1,
		},
	}

	_, err := httprestclient.NewProvider(httprestclient.ProviderParams{})(spec, nil)

	require.ErrorIs(t, err, tlsconfig.ErrIncompleteKeyPair)
	assert.ElementsMatch(t, []string{"base_url", "tls", "Settings.Timeout", "Settings.RetryCount"}, keys(t, err))
}
