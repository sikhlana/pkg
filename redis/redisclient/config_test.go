package redisclient_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/redis/redisclient"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

func TestConfigZeroValuesUseTheDefaults(t *testing.T) {
	t.Parallel()

	uo, err := redisclient.UniversalOptions(
		redisclient.Spec{
			Config: redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}}},
		},
	)
	require.NoError(t, err)

	assert.Equal(t, 10*time.Second, uo.DialTimeout)
	assert.Equal(t, time.Duration(-1), uo.ReadTimeout, "no read timeout")
	assert.Equal(t, time.Duration(-1), uo.WriteTimeout, "no write timeout")
	assert.True(t, uo.ContextTimeoutEnabled)
	assert.Equal(t, 10, uo.PoolSize)
	assert.Zero(t, uo.MinIdleConns)
	assert.Equal(t, 10, uo.MaxIdleConns)
	assert.Equal(t, 30*time.Minute, uo.ConnMaxLifetime)
	assert.Equal(t, 5*time.Minute, uo.ConnMaxIdleTime)
}

func TestConfigSetValuesWin(t *testing.T) {
	t.Parallel()

	uo, err := redisclient.UniversalOptions(redisclient.Spec{
		Config: redisclient.Config{
			Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}, Database: 3},
			User:     "app",
			Pool:     redisclient.PoolConfig{MaxConns: 20, MinIdleConns: 2, MaxIdleConns: 5},
		},
		ConnectTimeout: 2 * time.Second,
		ReadTimeout:    3 * time.Second,
		WriteTimeout:   4 * time.Second,
		Pool:           redisclient.PoolSettings{ConnMaxLifetime: time.Hour, ConnMaxIdleTime: time.Minute},
	})
	require.NoError(t, err)

	assert.Equal(t, []string{"cache.internal:6379"}, uo.Addrs)
	assert.Equal(t, "app", uo.Username)
	assert.Equal(t, 3, uo.DB)
	assert.Equal(t, 2*time.Second, uo.DialTimeout)
	assert.Equal(t, 3*time.Second, uo.ReadTimeout)
	assert.Equal(t, 4*time.Second, uo.WriteTimeout)
	assert.Equal(t, 20, uo.PoolSize)
	assert.Equal(t, 2, uo.MinIdleConns)
	assert.Equal(t, 5, uo.MaxIdleConns)
	assert.Equal(t, time.Hour, uo.ConnMaxLifetime)
	assert.Equal(t, time.Minute, uo.ConnMaxIdleTime)
}

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	valid := func(mutate func(*redisclient.Config)) redisclient.Config {
		cfg := redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}}}
		mutate(&cfg)

		return cfg
	}

	tests := []struct {
		name string
		cfg  redisclient.Config
		want error
		key  string
	}{
		{name: "one address", cfg: valid(func(*redisclient.Config) {})},
		{
			name: "sentinel with credentials and a database",
			cfg: valid(func(c *redisclient.Config) {
				c.Topology.Addrs = []string{"s1:26379", "s2:26379"}
				c.Topology.MasterName = "primary"
				c.Topology.SentinelUser = "sentinel"
				c.Topology.SentinelPassword = configvalue.Literal("pw")
				c.Topology.Database = 2
			}),
		},
		{name: "no addresses", cfg: valid(func(c *redisclient.Config) { c.Topology.Addrs = nil }), key: "addrs"},
		{
			name: "empty addresses",
			cfg:  valid(func(c *redisclient.Config) { c.Topology.Addrs = []string{} }),
			key:  "addrs",
		},
		{
			name: "IPv6 address",
			cfg:  valid(func(c *redisclient.Config) { c.Topology.Addrs = []string{"[fd00::10]:6379"} }),
		},
		{name: "IPv6 loopback", cfg: valid(func(c *redisclient.Config) { c.Topology.Addrs = []string{"[::1]:6379"} })},
		{
			name: "short host name",
			cfg:  valid(func(c *redisclient.Config) { c.Topology.Addrs = []string{"cache:6379"} }),
		},
		{
			name: "address without a host",
			cfg:  valid(func(c *redisclient.Config) { c.Topology.Addrs = []string{":6379"} }),
			want: redisclient.ErrInvalidAddress,
			key:  "addrs[0]",
		},
		{
			name: "address without a port",
			cfg:  valid(func(c *redisclient.Config) { c.Topology.Addrs = []string{"cache.internal"} }),
			want: redisclient.ErrInvalidAddress,
			key:  "addrs[0]",
		},
		{
			name: "IPv6 address without brackets",
			cfg:  valid(func(c *redisclient.Config) { c.Topology.Addrs = []string{"fd00::10:6379"} }),
			want: redisclient.ErrInvalidAddress,
			key:  "addrs[0]",
		},
		{
			name: "invalid second address",
			cfg:  valid(func(c *redisclient.Config) { c.Topology.Addrs = []string{"a:6379", "b:port"} }),
			want: redisclient.ErrInvalidAddress,
			key:  "addrs[1]",
		},
		{
			name: "negative database",
			cfg:  valid(func(c *redisclient.Config) { c.Topology.Database = -1 }),
			key:  "database",
		},
		{
			name: "database on several addresses",
			cfg: valid(func(c *redisclient.Config) {
				c.Topology.Addrs = []string{"a:6379", "b:6379"}
				c.Topology.Database = 2
			}),
			want: redisclient.ErrDatabaseInCluster,
			key:  "database",
		},
		{
			name: "database with the cluster flag",
			cfg: valid(func(c *redisclient.Config) {
				c.Topology.Cluster = true
				c.Topology.Database = 2
			}),
			want: redisclient.ErrDatabaseInCluster,
			key:  "database",
		},
		{
			name: "cluster with a master name",
			cfg: valid(func(c *redisclient.Config) {
				c.Topology.Cluster = true
				c.Topology.MasterName = "primary"
			}),
			want: redisclient.ErrClusterWithMasterName,
			key:  "cluster",
		},
		{
			name: "sentinel user without a master name",
			cfg:  valid(func(c *redisclient.Config) { c.Topology.SentinelUser = "sentinel" }),
			want: redisclient.ErrSentinelWithoutMasterName,
			key:  "sentinel_user",
		},
		{
			name: "sentinel password without a master name",
			cfg:  valid(func(c *redisclient.Config) { c.Topology.SentinelPassword = configvalue.Literal("pw") }),
			want: redisclient.ErrSentinelWithoutMasterName,
			key:  "sentinel_password",
		},
		{
			name: "negative max_conns",
			cfg:  valid(func(c *redisclient.Config) { c.Pool.MaxConns = -1 }),
			key:  "pool.max_conns",
		},
		{
			name: "negative min_idle_conns",
			cfg:  valid(func(c *redisclient.Config) { c.Pool.MinIdleConns = -1 }),
			key:  "pool.min_idle_conns",
		},
		{
			name: "negative max_idle_conns",
			cfg:  valid(func(c *redisclient.Config) { c.Pool.MaxIdleConns = -1 }),
			key:  "pool.max_idle_conns",
		},
		{
			name: "tls with a cert but no key",
			cfg: valid(func(c *redisclient.Config) {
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

	cfg := redisclient.Config{Pool: redisclient.PoolConfig{MaxConns: -1}}

	err := configvalidator.Validate(&cfg)

	assert.ElementsMatch(t, []string{"addrs", "pool.max_conns"}, keys(t, err))

	_, err = redisclient.NewProvider(redisclient.ProviderParams{})(redisclient.Spec{Config: cfg})

	assert.ElementsMatch(t, []string{"addrs", "pool.max_conns"}, keys(t, err))
}

func TestSettingsAreChecked(t *testing.T) {
	t.Parallel()

	tests := []struct {
		settings redisclient.Settings
		key      string
	}{
		{redisclient.Settings{ConnectTimeout: -time.Second}, "Settings.ConnectTimeout"},
		{redisclient.Settings{ReloadInterval: -time.Second}, "Settings.ReloadInterval"},
		{redisclient.Settings{ReadTimeout: -time.Second}, "Settings.ReadTimeout"},
		{redisclient.Settings{WriteTimeout: -time.Second}, "Settings.WriteTimeout"},
		{
			redisclient.Settings{Pool: redisclient.PoolSettings{ConnMaxLifetime: -time.Second}},
			"Settings.Pool.ConnMaxLifetime",
		},
		{
			redisclient.Settings{Pool: redisclient.PoolSettings{ConnMaxIdleTime: -time.Second}},
			"Settings.Pool.ConnMaxIdleTime",
		},
	}

	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			t.Parallel()

			_, err := redisclient.NewProvider(redisclient.ProviderParams{})(redisclient.Spec{
				Config:   redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}}},
				Settings: tt.settings,
			})

			assert.Equal(t, []string{tt.key}, keys(t, err))
			assert.ErrorContains(t, err, "validating settings: "+tt.key)
		})
	}
}

func TestTimeoutsAndLifetimesAreNotOperatorConfig(t *testing.T) {
	t.Parallel()

	keys := configKeys(reflect.TypeFor[redisclient.Config](), "")

	for _, key := range []string{
		"connect_timeout", "read_timeout", "write_timeout", "pool.conn_max_lifetime", "pool.conn_max_idle_time",
	} {
		assert.NotContains(t, keys, key)
	}

	assert.Contains(t, keys, "pool.max_conns", "the walk reaches the pool section")
}

func TestConfigReportsEveryCombinationAtOnce(t *testing.T) {
	t.Parallel()

	cfg := redisclient.Config{
		Topology: redisclient.Topology{
			Addrs:            []string{"a:6379", "b:6379"},
			Database:         2,
			SentinelUser:     "sentinel",
			SentinelPassword: configvalue.Literal("pw"),
		},
		TLS: tlsconfig.ClientConfig{Enabled: true, Cert: fileURI[[]byte]("/etc/tls/client.crt")},
	}

	err := configvalidator.Validate(&cfg)

	require.ErrorIs(t, err, redisclient.ErrDatabaseInCluster)
	require.ErrorIs(t, err, redisclient.ErrSentinelWithoutMasterName)
	require.ErrorIs(t, err, tlsconfig.ErrIncompleteKeyPair)
	assert.ElementsMatch(t, []string{"tls", "database", "sentinel_user", "sentinel_password"}, keys(t, err))
}

func TestConfigReportsAddressesAlongsideTheSections(t *testing.T) {
	t.Parallel()

	var cfg redisclient.Config

	cfg.Topology.Addrs = []string{":6379"}
	cfg.TLS = tlsconfig.ClientConfig{Enabled: true, Cert: fileURI[[]byte]("/etc/tls/client.crt")}
	cfg.Pool.MaxIdleConns = -1

	err := configvalidator.Validate(&cfg)

	require.ErrorIs(t, err, redisclient.ErrInvalidAddress)
	require.ErrorIs(t, err, tlsconfig.ErrIncompleteKeyPair)
	assert.ElementsMatch(t, []string{"addrs[0]", "tls", "pool.max_idle_conns"}, keys(t, err))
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

			cfg := redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}}}
			cfg.Pool.MaxConns = tt.max
			cfg.Pool.MinIdleConns = tt.min
			cfg.Pool.MaxIdleConns = 20
			cfg.Topology.Database = -1

			err := configvalidator.Validate(&cfg)

			if !tt.fails {
				assert.Equal(t, []string{"database"}, keys(t, err))

				return
			}

			require.ErrorIs(t, err, redisclient.ErrMinIdleConnsAboveMaxConns)
			assert.ElementsMatch(t, []string{"database", "pool.min_idle_conns"}, keys(t, err),
				"reported with the rest")
		})
	}
}

func TestConfigRejectsMoreMinIdleThanMaxIdleConns(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		maxIdle, min int
		fails        bool
	}{
		{name: "up to the default max idle", min: 10},
		{name: "above the default max idle", min: 11, fails: true},
		{name: "up to the set max idle", maxIdle: 4, min: 4},
		{name: "above the set max idle", maxIdle: 4, min: 5, fails: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}}}
			cfg.Pool.MaxConns = 20
			cfg.Pool.MaxIdleConns = tt.maxIdle
			cfg.Pool.MinIdleConns = tt.min

			err := configvalidator.Validate(&cfg)

			if !tt.fails {
				require.NoError(t, err)

				return
			}

			require.ErrorIs(t, err, redisclient.ErrMinIdleConnsAboveMaxIdleConns)
			assert.Equal(t, []string{"pool.min_idle_conns"}, keys(t, err))
		})
	}
}

func TestConfigTimeoutsFollowTheTopology(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		topology redisclient.Topology
		want     time.Duration
	}{
		{name: "single node", topology: redisclient.Topology{Addrs: []string{"a:6379"}}, want: -1},
		{
			name:     "several addresses",
			topology: redisclient.Topology{Addrs: []string{"a:6379", "b:6379"}},
			want:     30 * time.Second,
		},
		{
			name:     "cluster flag",
			topology: redisclient.Topology{Addrs: []string{"a:6379"}, Cluster: true},
			want:     30 * time.Second,
		},
		{
			name:     "sentinel",
			topology: redisclient.Topology{Addrs: []string{"s:26379"}, MasterName: "primary"},
			want:     30 * time.Second,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			uo, err := redisclient.UniversalOptions(redisclient.Spec{Config: redisclient.Config{Topology: tt.topology}})
			require.NoError(t, err)

			assert.Equal(t, tt.want, uo.ReadTimeout)
			assert.Equal(t, tt.want, uo.WriteTimeout)

			uo, err = redisclient.UniversalOptions(redisclient.Spec{
				Config:      redisclient.Config{Topology: tt.topology},
				ReadTimeout: 2 * time.Minute, WriteTimeout: 3 * time.Minute,
			})
			require.NoError(t, err)

			assert.Equal(t, 2*time.Minute, uo.ReadTimeout, "a set timeout wins")
			assert.Equal(t, 3*time.Minute, uo.WriteTimeout, "a set timeout wins")
		})
	}
}

func TestConfigConnectTimeoutBoundsTheDial(t *testing.T) {
	t.Parallel()

	uo, err := redisclient.UniversalOptions(
		redisclient.Spec{Config: redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"a:6379"}}}},
	)
	require.NoError(t, err)

	assert.Equal(t, 1, uo.DialerRetries, "one attempt, so the connect timeout bounds opening a connection")
}
