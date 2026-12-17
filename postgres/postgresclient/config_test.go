package postgresclient_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/postgres/postgresclient"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

func TestConfigZeroValuesUseTheDefaults(t *testing.T) {
	t.Parallel()

	pool := build(t, postgresclient.ProviderParams{}, postgresclient.Config{Host: "db.internal", User: "app"})
	cfg := pool.Config()

	assert.Equal(t, uint16(5432), cfg.ConnConfig.Port)
	assert.Equal(t, 10*time.Second, cfg.ConnConfig.ConnectTimeout)
	assert.Equal(t, int32(10), cfg.MaxConns)
	assert.Zero(t, cfg.MinIdleConns)
	assert.Zero(t, cfg.MinConns)
	assert.Equal(t, 30*time.Minute, cfg.MaxConnLifetime)
	assert.Equal(t, 5*time.Minute, cfg.MaxConnIdleTime)
	assert.Equal(t, time.Minute, cfg.HealthCheckPeriod)
}

func TestConfigSetValuesWin(t *testing.T) {
	t.Parallel()

	pool := buildSpec(t, postgresclient.ProviderParams{}, postgresclient.Spec{
		Config: postgresclient.Config{
			Host:     "db.internal",
			Port:     6432,
			User:     "app",
			Database: "orders",
			Pool:     postgresclient.PoolConfig{MaxConns: 20, MinIdleConns: 0},
		},
		Params:         map[string]string{"application_name": "orders", "search_path": "app"},
		ConnectTimeout: 3 * time.Second,
		Pool: postgresclient.PoolSettings{
			ConnMaxLifetime:   time.Hour,
			ConnMaxIdleTime:   time.Minute,
			HealthCheckPeriod: 30 * time.Second,
		},
	})
	cfg := pool.Config()

	assert.Equal(t, "db.internal", cfg.ConnConfig.Host)
	assert.Equal(t, uint16(6432), cfg.ConnConfig.Port)
	assert.Equal(t, "app", cfg.ConnConfig.User)
	assert.Equal(t, "orders", cfg.ConnConfig.Database)
	assert.Equal(t, map[string]string{"application_name": "orders", "search_path": "app"}, cfg.ConnConfig.RuntimeParams)
	assert.Equal(t, 3*time.Second, cfg.ConnConfig.ConnectTimeout)
	assert.Equal(t, int32(20), cfg.MaxConns)
	assert.Equal(t, time.Hour, cfg.MaxConnLifetime)
	assert.Equal(t, time.Minute, cfg.MaxConnIdleTime)
	assert.Equal(t, 30*time.Second, cfg.HealthCheckPeriod)
}

func TestConfigTakesAnIPv6Host(t *testing.T) {
	t.Parallel()

	cc := build(
		t,
		postgresclient.ProviderParams{},
		postgresclient.Config{Host: "fd00::10", User: "app"},
	).Config().
		ConnConfig

	assert.Equal(t, "fd00::10", cc.Host)
}

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	valid := func(mutate func(*postgresclient.Config)) postgresclient.Config {
		cfg := postgresclient.Config{Host: "db.internal", User: "app"}
		mutate(&cfg)

		return cfg
	}

	tests := []struct {
		name string
		cfg  postgresclient.Config
		want error
		key  string
	}{
		{name: "host and user", cfg: valid(func(*postgresclient.Config) {})},
		{name: "IPv6 host", cfg: valid(func(c *postgresclient.Config) { c.Host = "fd00::10" })},
		{name: "no host", cfg: valid(func(c *postgresclient.Config) { c.Host = "" }), key: "host"},
		{name: "no user", cfg: valid(func(c *postgresclient.Config) { c.User = "" }), key: "user"},
		{name: "negative port", cfg: valid(func(c *postgresclient.Config) { c.Port = -1 }), key: "port"},
		{name: "port too high", cfg: valid(func(c *postgresclient.Config) { c.Port = 65536 }), key: "port"},
		{
			name: "negative max_conns",
			cfg:  valid(func(c *postgresclient.Config) { c.Pool.MaxConns = -1 }),
			key:  "pool.max_conns",
		},
		{
			name: "negative min_idle_conns",
			cfg:  valid(func(c *postgresclient.Config) { c.Pool.MinIdleConns = -1 }),
			key:  "pool.min_idle_conns",
		},
		{
			name: "tls with a cert but no key",
			cfg: valid(func(c *postgresclient.Config) {
				c.TLS = tlsconfig.ClientConfig{Enabled: true, Cert: fileURI[[]byte]("/etc/tls/client.crt")}
			}),
			want: tlsconfig.ErrIncompleteKeyPair,
			key:  "tls",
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

func TestConfigReportsEveryProblemAtOnce(t *testing.T) {
	t.Parallel()

	cfg := postgresclient.Config{User: "app", Pool: postgresclient.PoolConfig{MaxConns: -1}}

	err := configvalidator.Validate(&cfg)

	assert.ElementsMatch(t, []string{"host", "pool.max_conns"}, keys(t, err))

	_, err = postgresclient.NewProvider(postgresclient.ProviderParams{})(postgresclient.Spec{Config: cfg})

	assert.ElementsMatch(t, []string{"host", "pool.max_conns"}, keys(t, err))
}

func TestSettingsAreChecked(t *testing.T) {
	t.Parallel()

	tests := []struct {
		settings postgresclient.Settings
		key      string
	}{
		{postgresclient.Settings{ConnectTimeout: -time.Second}, "Settings.ConnectTimeout"},
		{postgresclient.Settings{ReloadInterval: -time.Second}, "Settings.ReloadInterval"},
		{
			postgresclient.Settings{Pool: postgresclient.PoolSettings{ConnMaxLifetime: -time.Second}},
			"Settings.Pool.ConnMaxLifetime",
		},
		{
			postgresclient.Settings{Pool: postgresclient.PoolSettings{ConnMaxIdleTime: -time.Second}},
			"Settings.Pool.ConnMaxIdleTime",
		},
		{
			postgresclient.Settings{Pool: postgresclient.PoolSettings{HealthCheckPeriod: -time.Minute}},
			"Settings.Pool.HealthCheckPeriod",
		},
	}

	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			t.Parallel()

			_, err := postgresclient.NewProvider(postgresclient.ProviderParams{})(postgresclient.Spec{
				Config:   postgresclient.Config{Host: "db.internal", User: "app"},
				Settings: tt.settings,
			})

			assert.Equal(t, []string{tt.key}, keys(t, err))
			assert.ErrorContains(t, err, "validating settings: "+tt.key)
		})
	}
}

func TestParamsTimeoutsAndLifetimesAreNotOperatorConfig(t *testing.T) {
	t.Parallel()

	keys := configKeys(reflect.TypeFor[postgresclient.Config](), "")

	for _, key := range []string{
		"params", "connect_timeout", "pool.conn_max_lifetime", "pool.conn_max_idle_time", "pool.health_check_period",
	} {
		assert.NotContains(t, keys, key)
	}

	assert.Contains(t, keys, "pool.max_conns", "the walk reaches the pool section")
}

func TestConfigRejectsMoreIdleConnsThanMaxConns(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		max, min int
		fails    bool
	}{
		{name: "up to the default max", min: 10},
		{name: "above the default max", min: 11, fails: true},
		{name: "up to the set max", max: 4, min: 4},
		{name: "above the set max", max: 4, min: 5, fails: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := postgresclient.Config{Host: "db.internal", User: "app"}
			cfg.Pool.MaxConns = int32(tt.max)
			cfg.Pool.MinIdleConns = int32(tt.min)
			cfg.Port = -1

			err := configvalidator.Validate(&cfg)

			if !tt.fails {
				assert.Equal(t, []string{"port"}, keys(t, err))

				return
			}

			require.ErrorIs(t, err, postgresclient.ErrMinIdleConnsAboveMaxConns)
			assert.ElementsMatch(t, []string{"port", "pool.min_idle_conns"}, keys(t, err),
				"reported with the tags")
		})
	}
}
