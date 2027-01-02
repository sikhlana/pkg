package queue_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configloader"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/queue"
)

// amqpSection is the section of the backend the tests register as amqp.
type amqpSection struct {
	Addr string `mapstructure:"addr" validate:"required"`
}

// appBackends is the backend sections of an app that lists amqp.
type appBackends struct {
	AMQP amqpSection `mapstructure:"amqp" validate:"-"`
}

// provideAMQP registers f as amqp, once a broker's section is found to be right.
func provideAMQP(f *fakeBackend) fx.Option {
	return queue.ProvideBackend("amqp", func() func(string, amqpSection) (queue.Backend, error) {
		return func(name string, c amqpSection) (queue.Backend, error) {
			if err := configvalidator.Validate(&c); err != nil {
				return nil, err
			}

			return f.factory()(name, struct{}{}), nil
		}
	})
}

func TestPolicyDefaults(t *testing.T) {
	t.Parallel()

	got := queue.Resolve(queue.Settings{}, queue.Policy{})

	assert.Equal(t, queue.Policy{
		HandlerTimeout: queue.DefaultHandlerTimeout,
		MaxAttempts:    queue.DefaultMaxAttempts,
		RetryDelay:     queue.DefaultRetryDelay,
		RetryMaxDelay:  queue.DefaultRetryMaxDelay,
		OnExhausted:    queue.OnExhaustedDeadLetter,
	}, got)
	assert.Equal(t, 30*time.Second, got.HandlerTimeout)
	assert.Equal(t, 5, got.MaxAttempts)
	assert.Equal(t, time.Second, got.RetryDelay)
	assert.Equal(t, 5*time.Minute, got.RetryMaxDelay)
	assert.Equal(t, 1, queue.DefaultConcurrency)
	assert.Equal(t, 5*time.Second, queue.SettleTimeout)
}

func TestPolicySettingsWin(t *testing.T) {
	t.Parallel()

	global := queue.Policy{
		HandlerTimeout: time.Minute,
		MaxAttempts:    3,
		RetryDelay:     2 * time.Second,
		RetryMaxDelay:  time.Minute,
		OnExhausted:    queue.OnExhaustedDrop,
	}

	assert.Equal(t, global, queue.Resolve(queue.Settings{Policy: global}, queue.Policy{}))
}

func TestPolicyHandlersOwnWins(t *testing.T) {
	t.Parallel()

	own := queue.Policy{
		HandlerTimeout: 4 * time.Hour,
		MaxAttempts:    10,
		RetryDelay:     3 * time.Second,
		RetryMaxDelay:  time.Hour,
		OnExhausted:    queue.OnExhaustedDeadLetter,
	}
	s := queue.Settings{
		HandlerTimeout: 2 * time.Minute,
		MaxAttempts:    5,
		RetryDelay:     time.Second,
		RetryMaxDelay:  time.Minute,
		OnExhausted:    queue.OnExhaustedDrop,
	}

	assert.Equal(t, own, queue.Resolve(s, own))
	assert.Equal(t, 5, queue.Resolve(s, queue.Policy{}).MaxAttempts, "a handler without a policy keeps the global one")
}

func TestPolicyUnsetFieldsFallThrough(t *testing.T) {
	t.Parallel()

	got := queue.Resolve(queue.Settings{RetryDelay: 2 * time.Second}, queue.Policy{MaxAttempts: 10})

	assert.Equal(t, 10, got.MaxAttempts)
	assert.Equal(t, 2*time.Second, got.RetryDelay, "a field the handler's policy leaves unset comes from the settings")
	assert.Equal(t, queue.DefaultHandlerTimeout, got.HandlerTimeout, "a field neither sets is the default")
}

func TestPolicyHandlerTimeoutOrder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		settings queue.Settings
		own      queue.Policy
		want     time.Duration
	}{
		{name: "default", want: 30 * time.Second},
		{
			name:     "global",
			settings: queue.Settings{Policy: queue.Policy{HandlerTimeout: 2 * time.Minute}},
			want:     2 * time.Minute,
		},
		{
			name:     "the handler's over the global",
			settings: queue.Settings{Policy: queue.Policy{HandlerTimeout: 2 * time.Minute}},
			own:      queue.Policy{HandlerTimeout: 4 * time.Hour},
			want:     4 * time.Hour,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, queue.Resolve(tt.settings, tt.own).HandlerTimeout)
		})
	}
}

func TestConfigConcurrencyOrder(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		cfg              entry
		orders, invoices int
	}{
		"the queue's entry, then the broker's": {
			cfg:    entry{Concurrency: 2, Queues: map[string]queue.Limits{"orders": {Concurrency: 4}}},
			orders: 4, invoices: 2,
		},
		"the default": {orders: queue.DefaultConcurrency, invoices: queue.DefaultConcurrency},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFakeBackend()

			start(t, receiving(f, tc.cfg, handle("orders", noop), handle("invoices", noop)))

			assert.Equal(t, tc.orders, f.options("orders").Concurrency)
			assert.Equal(t, tc.invoices, f.options("invoices").Concurrency)
		})
	}
}

func TestPolicyIsNotOperatorConfig(t *testing.T) {
	t.Parallel()

	keys := configKeys(reflect.TypeFor[queue.BrokerConfig[appBackends]](), "")

	assert.ElementsMatch(t, []string{"backend", "concurrency", "queues", "amqp.addr"}, keys)
	assert.ElementsMatch(t, []string{"concurrency"}, configKeys(reflect.TypeFor[queue.Limits](), ""),
		"a queue's entry holds only its concurrency")
}

// load loads an app's config from a file holding yaml, and the environment, as the app does. Its field has no dive tag.
func load(t *testing.T, yaml string) (queue.Config[appBackends], error) {
	t.Helper()

	type appConfig struct {
		Queue queue.Config[appBackends] `mapstructure:"queue"`
	}

	path := filepath.Join(t.TempDir(), "app.yaml")
	require.NoError(t, os.WriteFile(path, []byte(yaml), 0o600))

	cfg, err := configloader.Load(configloader.Options[appConfig]{Name: "app", Filename: path})

	return cfg.Queue, err
}

func TestConfigLoads(t *testing.T) {
	t.Setenv("APP_QUEUE_PARTNER_BACKEND", "amqp")
	t.Setenv("APP_QUEUE_PARTNER_AMQP_ADDR", "partner:5672")

	// The scratch broker's amqp section has no address, and nothing checks it as the config loads.
	cfg, err := load(t, `
queue:
  main:
    backend: amqp
    concurrency: 2
    queues:
      orders: {concurrency: 4}
    amqp: {addr: "main:5672"}
  scratch:
    backend: memory
    amqp: {}
  partner:
`)
	require.NoError(t, err)

	assert.Equal(t, queue.Config[appBackends]{
		"main": {
			Backend:     "amqp",
			Concurrency: 2,
			Queues:      map[string]queue.Limits{"orders": {Concurrency: 4}},
			Backends:    appBackends{AMQP: amqpSection{Addr: "main:5672"}},
		},
		"scratch": {Backend: "memory"},
		"partner": {Backend: "amqp", Backends: appBackends{AMQP: amqpSection{Addr: "partner:5672"}}},
	}, cfg)
}

func TestConfigWithANegativeConcurrencyFailsToLoad(t *testing.T) {
	for name, tc := range map[string]struct {
		env  string
		yaml string
		key  string
	}{
		"a broker's, from the file": {
			yaml: "queue: {main: {concurrency: -1}}",
			key:  "queue.main.concurrency",
		},
		"a broker's, from the environment": {
			env:  "APP_QUEUE_MAIN_CONCURRENCY",
			yaml: "queue: {main: }",
			key:  "queue.main.concurrency",
		},
		"a queue's, from the file": {
			yaml: "queue: {main: {queues: {orders: {concurrency: -1}}}}",
			key:  "queue.main.queues.orders.concurrency",
		},
		"a queue's, from the environment": {
			env:  "APP_QUEUE_MAIN_QUEUES_ORDERS_CONCURRENCY",
			yaml: "queue: {main: {queues: {orders: }}}",
			key:  "queue.main.queues.orders.concurrency",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.env != "" {
				t.Setenv(tc.env, "-1")
			}

			_, err := load(t, tc.yaml)

			assert.ErrorContains(t, err, tc.key+": fails gte=0")
		})
	}
}

func TestConfigReportsANegativeConcurrencyOnceUnderADiveTag(t *testing.T) {
	t.Parallel()

	cfg := struct {
		Queue queue.Config[noBackends] `mapstructure:"queue" validate:"dive"`
	}{Queue: queue.Config[noBackends]{"main": {Concurrency: -1}}}

	assert.EqualError(t, configvalidator.Validate(&cfg), "queue.main.concurrency: fails gte=0")
}

func TestConfigConstructorOfAnotherShapeFailsStartup(t *testing.T) {
	t.Parallel()

	for name, constructor := range map[string]any{
		"a pointer to a Config":         func() *queue.Config[noBackends] { return nil },
		"a map, not a Config":           func() map[string]entry { return nil },
		"sections that aren't a struct": func() queue.Config[int] { return nil },
	} {
		err := unusedErr(queue.Module, queue.ProvideConfig(constructor))

		require.ErrorIs(t, err, queue.ErrInvalidBuild, name)
		assert.ErrorContains(t, err, reflect.TypeOf(constructor).Out(0).String(), name)
	}
}

func TestConfigWhoseInputIsMissingFailsStartup(t *testing.T) {
	t.Parallel()

	type appConfig struct{ Queue queue.Config[noBackends] }

	err := unusedErr(queue.Module,
		queue.ProvideConfig(func(c appConfig) queue.Config[noBackends] { return c.Queue }))

	assert.ErrorContains(t, err, "missing type: queue_test.appConfig")
}
