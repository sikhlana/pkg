package httpbroadcast_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/config/configsize"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpbroadcast"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httpserver"
)

func TestSettingsNegativeFailTheBuild(t *testing.T) {
	t.Parallel()

	s := httpbroadcast.Settings{
		Publish:   httpbroadcast.PublishSettings{RetryAttempts: -1, RetryMaxDelay: -time.Second},
		Subscribe: httpbroadcast.SubscribeSettings{BodyLimit: -1},
	}

	_, err := httpbroadcast.New(s, httpbroadcast.Params{
		ServerProvider: servers(),
		ClientProvider: newNetwork().clients(),
	})

	errs, found := errors.AsType[configvalidator.Errors](err)
	require.True(t, found)

	var keys []string

	for _, e := range errs {
		violation, isViolation := errors.AsType[*configvalidator.Error](e)
		require.True(t, isViolation)

		keys = append(keys, violation.Key)
	}

	assert.ElementsMatch(t, []string{
		"Settings.Publish.RetryAttempts",
		"Settings.Publish.RetryMaxDelay",
		"Settings.Subscribe.BodyLimit",
	}, keys)
}

func TestSettingsAreNotConfigKeys(t *testing.T) {
	t.Parallel()

	keys := configKeys(reflect.TypeFor[httpbroadcast.Config](), "")

	assert.Subset(t, keys, []string{"publish.service", "publish.port", "subscribe.port", "subscribe.peer_name"})

	for _, key := range []string{
		"publish.retry_attempts",
		"publish.retry_max_delay",
		"subscribe.body_limit",
		"publish.timeout",
		"publish.max_conns_per_host",
		"subscribe.read_timeout",
		"subscribe.write_timeout",
	} {
		assert.NotContains(t, keys, key)
	}
}

func TestModuleTakesItsSettings(t *testing.T) {
	t.Parallel()

	tests := map[string]fx.Option{
		"WithSettings": httpbroadcast.WithSettings(
			httpbroadcast.Settings{Publish: httpbroadcast.PublishSettings{RetryAttempts: -1}},
		),
		"AsSettings": fx.Provide(httpbroadcast.AsSettings(func() httpbroadcast.Settings {
			return httpbroadcast.Settings{Publish: httpbroadcast.PublishSettings{RetryAttempts: -1}}
		})),
	}

	for name, settings := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, hc := replicaConfig("http")
			app := fx.New(
				fx.NopLogger,
				httpserver.Module,
				httpclient.Module,
				httpbroadcast.Module,
				broadcast.Module,
				fx.Supply(broadcast.Config{}, hc),
				settings,
			)

			require.Error(t, app.Err())
			assert.Contains(t, app.Err().Error(), "Settings.Publish.RetryAttempts")
		})
	}
}

func TestDefaultsAreUnchanged(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 3, httpbroadcast.DefaultRetryAttempts)
	assert.Equal(t, time.Second, httpbroadcast.DefaultRetryMaxDelay)
	assert.Equal(t, configsize.MiB, httpbroadcast.DefaultBodyLimit)
}
