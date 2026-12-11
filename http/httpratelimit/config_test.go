package httpratelimit_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpratelimit"
)

func TestLimitDefaultsPerField(t *testing.T) {
	t.Parallel()

	unset := httpratelimit.LimitConfig{}
	assert.Equal(t, httpratelimit.DefaultEvery, unset.ResolvedEvery())
	assert.Equal(t, httpratelimit.DefaultBurst, unset.ResolvedBurst())

	burstOnly := httpratelimit.LimitConfig{Burst: 5}
	assert.Equal(t, time.Second, burstOnly.ResolvedEvery(), "an entry setting only burst keeps the default every")
	assert.Equal(t, 5, burstOnly.ResolvedBurst())

	everyOnly := httpratelimit.LimitConfig{Every: 12 * time.Second}
	assert.Equal(t, 12*time.Second, everyOnly.ResolvedEvery())
	assert.Equal(t, 60, everyOnly.ResolvedBurst(), "an entry setting only every keeps the default burst")
}

func TestNegativeLimitsFailValidation(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		key string
		cfg httpratelimit.Config
	}{
		{"default.every", httpratelimit.Config{Default: httpratelimit.LimitConfig{Every: -time.Second}}},
		{"limiters.login.burst", httpratelimit.Config{
			Limiters: map[string]httpratelimit.LimitConfig{"login": {Burst: -1}},
		}},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Parallel()

			err := configvalidator.Validate(&tc.cfg)
			require.Error(t, err)

			verr, ok := errors.AsType[*configvalidator.Error](err)
			require.True(t, ok, "got %v", err)
			assert.Equal(t, tc.key, verr.Key)
		})
	}
}

func TestZeroLimitsPassValidation(t *testing.T) {
	t.Parallel()

	require.NoError(t, configvalidator.Validate(&httpratelimit.Config{
		Limiters: map[string]httpratelimit.LimitConfig{"login": {}},
	}))
}

func TestOverflowingLimitFailsValidation(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		key string
		cfg httpratelimit.Config
	}{
		{"default", httpratelimit.Config{Default: httpratelimit.LimitConfig{Every: time.Hour, Burst: 10_000_000}}},
		{"limiters.login", httpratelimit.Config{
			Limiters: map[string]httpratelimit.LimitConfig{"login": {Every: time.Hour, Burst: 10_000_000}},
		}},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Parallel()

			err := configvalidator.Validate(&tc.cfg)
			require.ErrorIs(t, err, httpratelimit.ErrLimitTooLong)

			verr, ok := errors.AsType[*configvalidator.Error](err)
			require.True(t, ok, "got %v", err)
			assert.Equal(t, tc.key, verr.Key)
		})
	}

	require.NoError(t, configvalidator.Validate(&httpratelimit.Config{
		Default: httpratelimit.LimitConfig{Every: time.Hour, Burst: 1_000_000},
	}), "a long limit that fits passes")
}
