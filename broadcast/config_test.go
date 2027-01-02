package broadcast_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/config/configvalidator"
)

// redisSection is the section of the backend the tests register as redis.
type redisSection struct {
	ChannelPrefix string `mapstructure:"channel_prefix" validate:"required"`
}

// httpSection is that of the one they register as http.
type httpSection struct {
	Path string `mapstructure:"path" validate:"required"`
}

// appBackends is the backend sections of an app that lists both.
type appBackends struct {
	Redis redisSection `mapstructure:"redis" validate:"-"`
	HTTP  httpSection  `mapstructure:"http"  validate:"-"`
}

// checking returns a constructor of a factory that builds h's backend once it finds its section, a C, to be right.
func checking[C any](h *hub) func() func(C) (broadcast.Backend, error) {
	return func() func(C) (broadcast.Backend, error) {
		return func(c C) (broadcast.Backend, error) {
			if err := configvalidator.Validate(&c); err != nil {
				return nil, err
			}

			return h.backend(), nil
		}
	}
}

func TestConfigHoldsOnlyTheChoiceAndTheAppsSections(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []string{"backend", "redis.channel_prefix", "http.path"},
		configKeys(reflect.TypeFor[broadcast.Config[appBackends]](), ""))

	cfg := broadcast.Config[appBackends]{}
	require.NoError(t, configvalidator.Validate(&cfg), "neither the choice nor a section is checked as it loads")
}

func TestOnlyThePickedBackendsSectionIsChecked(t *testing.T) {
	t.Parallel()

	redis, http := &hub{}, &hub{}

	r := start(t,
		broadcast.Module,
		broadcast.ProvideBackend("redis", checking[redisSection](redis)),
		broadcast.ProvideBackend("http", checking[httpSection](http)),
		provideConfig(broadcast.Config[appBackends]{
			Backend:  "redis",
			Backends: appBackends{Redis: redisSection{ChannelPrefix: "orders"}},
		}),
		ignoring("cache.evict"),
	)

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"))
	assert.Len(t, redis.published(t), 1)
	assert.Zero(t, http.built.Load())
}

func TestPickedBackendsSectionIsCheckedOnceSomethingBroadcasts(t *testing.T) {
	t.Parallel()

	opts := []fx.Option{
		broadcast.ProvideBackend("redis", checking[redisSection](&hub{})),
		broadcast.ProvideBackend("http", checking[httpSection](&hub{})),
		provideConfig(broadcast.Config[appBackends]{Backend: "redis"}),
	}

	require.NoError(t, unusedErr(opts...))

	for name, use := range map[string]fx.Option{
		"broadcaster": fx.Invoke(func(*broadcast.Broadcaster) {}),
		"sender":      fx.Invoke(func(broadcast.Sender) {}),
		"receiver":    fx.Invoke(func(*broadcast.Receiver) {}),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.ErrorContains(t, unusedErr(append([]fx.Option{use}, opts...)...),
				"broadcast.redis.channel_prefix: fails required")
		})
	}
}

func TestSectionForABackendTheAppDoesNotListFailsStartup(t *testing.T) {
	t.Parallel()

	err := unusedErr(
		broadcast.ProvideBackend("redis", checking[redisSection](&hub{})),
		provideConfig(broadcast.Config[appBackends]{Backend: "redis"}),
	)

	require.ErrorIs(t, err, broadcast.ErrUndeclared)
	require.ErrorContains(t, err, "field HTTP")
	assert.ErrorContains(t, err, "registered: redis")
}

func TestSectionOfAnotherTypeFailsStartup(t *testing.T) {
	t.Parallel()

	type backends struct {
		Redis httpSection `mapstructure:"redis" validate:"-"`
	}

	err := unusedErr(
		broadcast.ProvideBackend("redis", checking[redisSection](&hub{})),
		provideConfig(broadcast.Config[backends]{}),
	)

	require.ErrorIs(t, err, broadcast.ErrInvalidBuild)
	require.ErrorContains(t, err, "broadcast_test.httpSection")
	assert.ErrorContains(t, err, "broadcast_test.redisSection")
}

func TestConfigEmbeddedInTheAppsOwnFailsStartup(t *testing.T) {
	t.Parallel()

	// The section's shape before the app's sections were broadcast's type parameter: its own field would go unread.
	type section struct {
		broadcast.Config[noBackends] `mapstructure:",squash"`

		Redis redisSection `mapstructure:"redis" validate:"-"`
	}

	err := unusedErr(broadcast.ProvideLocal(), broadcast.ProvideConfig(func() section { return section{} }))

	require.ErrorIs(t, err, broadcast.ErrInvalidBuild)
	assert.ErrorContains(t, err, "broadcast_test.section")
}

func TestConfigWhoseInputIsMissingFailsStartup(t *testing.T) {
	t.Parallel()

	type appConfig struct{ Broadcast broadcast.Config[noBackends] }

	err := unusedErr(broadcast.ProvideLocal(),
		broadcast.ProvideConfig(func(c appConfig) broadcast.Config[noBackends] { return c.Broadcast }))

	assert.ErrorContains(t, err, "missing type: broadcast_test.appConfig")
}
