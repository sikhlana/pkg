package mysqlclient_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/mysql/mysqlclient"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

func TestConfigZeroValuesUseTheDefaults(t *testing.T) {
	t.Parallel()

	cfg := mysqlclient.Config{Host: "db.internal"}

	driverCfg, err := mysqlclient.DriverConfig(mysqlclient.Spec{Config: cfg})
	require.NoError(t, err)

	assert.Equal(t, "db.internal:3306", driverCfg.Addr)
	assert.Equal(t, 10*time.Second, driverCfg.Timeout)
	assert.Zero(t, driverCfg.ReadTimeout, "no read timeout")
	assert.Zero(t, driverCfg.WriteTimeout, "no write timeout")
	assert.Equal(t, 10, build(t, mysqlclient.ProviderParams{}, cfg).Stats().MaxOpenConnections)
}

func TestConfigSetValuesWin(t *testing.T) {
	t.Parallel()

	spec := mysqlclient.Spec{
		Config: mysqlclient.Config{
			Host:     "db.internal",
			Port:     3307,
			User:     "app",
			Database: "orders",
			Pool:     mysqlclient.PoolConfig{MaxConns: 20},
		},
		Params:         map[string]string{"sql_mode": "'ANSI'"},
		ConnectTimeout: 3 * time.Second,
		ReadTimeout:    4 * time.Second,
		WriteTimeout:   5 * time.Second,
	}

	driverCfg, err := mysqlclient.DriverConfig(spec)
	require.NoError(t, err)

	assert.Equal(t, "db.internal:3307", driverCfg.Addr)
	assert.Equal(t, "app", driverCfg.User)
	assert.Equal(t, "orders", driverCfg.DBName)
	assert.Equal(t, map[string]string{"sql_mode": "'ANSI'", "time_zone": "'+00:00'"}, driverCfg.Params)
	assert.Equal(t, 3*time.Second, driverCfg.Timeout)
	assert.Equal(t, 4*time.Second, driverCfg.ReadTimeout)
	assert.Equal(t, 5*time.Second, driverCfg.WriteTimeout)
	assert.Equal(t, 20, buildSpec(t, mysqlclient.ProviderParams{}, spec).Stats().MaxOpenConnections)
}

func TestConfigBracketsAnIPv6Host(t *testing.T) {
	t.Parallel()

	driverCfg, err := mysqlclient.DriverConfig(mysqlclient.Spec{Config: mysqlclient.Config{Host: "fd00::10"}})
	require.NoError(t, err)

	assert.Equal(t, "[fd00::10]:3306", driverCfg.Addr)
}

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	valid := func(mutate func(*mysqlclient.Config)) mysqlclient.Config {
		cfg := mysqlclient.Config{Host: "db.internal"}
		mutate(&cfg)

		return cfg
	}

	tests := []struct {
		name string
		cfg  mysqlclient.Config
		want error
		key  string
	}{
		{name: "host alone", cfg: valid(func(*mysqlclient.Config) {})},
		{name: "IPv6 host", cfg: valid(func(c *mysqlclient.Config) { c.Host = "fd00::10" })},
		{name: "no host", cfg: valid(func(c *mysqlclient.Config) { c.Host = "" }), key: "host"},
		{name: "negative port", cfg: valid(func(c *mysqlclient.Config) { c.Port = -1 }), key: "port"},
		{name: "port too high", cfg: valid(func(c *mysqlclient.Config) { c.Port = 65536 }), key: "port"},
		{
			name: "negative max_conns",
			cfg:  valid(func(c *mysqlclient.Config) { c.Pool.MaxConns = -1 }),
			key:  "pool.max_conns",
		},
		{
			name: "negative max_idle_conns",
			cfg:  valid(func(c *mysqlclient.Config) { c.Pool.MaxIdleConns = -1 }),
			key:  "pool.max_idle_conns",
		},
		{
			name: "tls with a cert but no key",
			cfg: valid(func(c *mysqlclient.Config) {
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

	cfg := mysqlclient.Config{Pool: mysqlclient.PoolConfig{MaxConns: -1}}

	err := configvalidator.Validate(&cfg)

	assert.ElementsMatch(t, []string{"host", "pool.max_conns"}, keys(t, err))

	_, err = mysqlclient.NewProvider(mysqlclient.ProviderParams{})(mysqlclient.Spec{Config: cfg})

	assert.ElementsMatch(t, []string{"host", "pool.max_conns"}, keys(t, err))
}

func TestSettingsAreChecked(t *testing.T) {
	t.Parallel()

	tests := []struct {
		settings mysqlclient.Settings
		key      string
	}{
		{mysqlclient.Settings{ConnectTimeout: -time.Second}, "Settings.ConnectTimeout"},
		{mysqlclient.Settings{ReloadInterval: -time.Second}, "Settings.ReloadInterval"},
		{mysqlclient.Settings{ReadTimeout: -time.Second}, "Settings.ReadTimeout"},
		{mysqlclient.Settings{WriteTimeout: -time.Second}, "Settings.WriteTimeout"},
		{
			mysqlclient.Settings{Pool: mysqlclient.PoolSettings{ConnMaxLifetime: -time.Second}},
			"Settings.Pool.ConnMaxLifetime",
		},
		{
			mysqlclient.Settings{Pool: mysqlclient.PoolSettings{ConnMaxIdleTime: -time.Second}},
			"Settings.Pool.ConnMaxIdleTime",
		},
	}

	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			t.Parallel()

			_, err := mysqlclient.NewProvider(mysqlclient.ProviderParams{})(mysqlclient.Spec{
				Config:   mysqlclient.Config{Host: "db.internal"},
				Settings: tt.settings,
			})

			assert.Equal(t, []string{tt.key}, keys(t, err))
			assert.ErrorContains(t, err, "validating settings: "+tt.key)
		})
	}
}

func TestParamsTimeoutsAndLifetimesAreNotOperatorConfig(t *testing.T) {
	t.Parallel()

	keys := configKeys(reflect.TypeFor[mysqlclient.Config](), "")

	for _, key := range []string{
		"params", "connect_timeout", "read_timeout", "write_timeout", "pool.conn_max_lifetime", "pool.conn_max_idle_time",
	} {
		assert.NotContains(t, keys, key)
	}

	assert.Contains(t, keys, "pool.max_conns", "the walk reaches the pool section")
}
