package rediscache_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/redis/rediscache"
	"go.saifmahmud.name/pkg/redis/redisclient"
)

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	valid := rediscache.Config{
		KeyPrefix: "billing",
		Client:    redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"127.0.0.1:6379"}}},
	}

	require.NoError(t, valid.Validate())

	for _, prefix := range []string{"billing-eu", "billing_eu", "billing.eu", "Billing2"} {
		cfg := valid
		cfg.KeyPrefix = prefix

		require.NoError(t, cfg.Validate(), prefix)
	}

	err := rediscache.Config{KeyPrefix: "billing:prod"}.Validate()

	require.ErrorIs(t, err, rediscache.ErrInvalidKeyPrefix)
	assert.Contains(t, err.Error(), "key_prefix")
	assert.Contains(t, err.Error(), "client.addrs")
}

func TestInvalidPrefixFailsStartup(t *testing.T) {
	t.Parallel()

	for name, prefix := range map[string]string{"empty": "", "colon": "billing:prod", "space": "billing prod"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rec := newRecorder()
			a := app(t, instance, rediscache.Config{
				KeyPrefix: prefix,
				Client:    redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"127.0.0.1:6379"}}},
			}, rec)

			require.NoError(t, a.Err())

			err := a.Start(t.Context())

			require.Error(t, err)
			assert.Contains(t, err.Error(), "redis.app.key_prefix")

			if prefix == "" {
				assert.Contains(t, err.Error(), "required")
			} else {
				require.ErrorIs(t, err, rediscache.ErrInvalidKeyPrefix)
			}

			assert.Zero(t, rec.builds.Load(), "no client is built for an invalid section")
		})
	}
}

func TestInvalidClientSectionFailsStartup(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	a := app(t, instance, rediscache.Config{KeyPrefix: "billing"}, rec)

	require.NoError(t, a.Err())

	err := a.Start(t.Context())

	require.Error(t, err)
	assert.Contains(t, err.Error(), "redis.app.client.addrs")
	assert.Zero(t, rec.builds.Load(), "no client is built for an invalid section")
}

func TestClientProblemsAreReportedWithAMissingPrefix(t *testing.T) {
	t.Parallel()

	err := newStore(t, rediscache.Params{Name: instance, Provider: newRecorder().provider()}).Open(t.Context())

	require.Error(t, err)
	assert.Contains(t, err.Error(), "redis.app.key_prefix")
	assert.Contains(t, err.Error(), "redis.app.client.addrs")
}

func TestClientTagFailureDoesntHideThePrefix(t *testing.T) {
	t.Parallel()

	err := newStore(t, rediscache.Params{
		Name: instance,
		Config: rediscache.Config{
			KeyPrefix: "billing:prod",
			Client: redisclient.Config{
				Topology:       redisclient.Topology{Addrs: []string{"127.0.0.1:6379"}},
				ConnectTimeout: -time.Second,
			},
		},
		Provider: newRecorder().provider(),
	}).Open(t.Context())

	require.ErrorIs(t, err, rediscache.ErrInvalidKeyPrefix)
	assert.Contains(t, err.Error(), "redis.app.client.connect_timeout")
	assert.Equal(t, 1, strings.Count(err.Error(), "redis.app.key_prefix"), "reported once")
}

func TestNewRequiresAPlainName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "a:b", "a b"} {
		_, err := rediscache.New(rediscache.Params{Name: name, Provider: newRecorder().provider()})

		require.ErrorIs(t, err, cache.ErrInvalidName, "%q", name)
	}
}
