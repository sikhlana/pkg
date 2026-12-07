package amqpclient_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// minimal returns a Config with only what's required set.
func minimal() amqpclient.Config {
	return amqpclient.Config{Addrs: []string{"broker.internal:5672"}, User: "orders"}
}

func TestConfigDefaults(t *testing.T) {
	t.Parallel()

	cfg := minimal()

	require.NoError(t, configvalidator.Validate(&cfg))
	assert.Equal(t, amqpclient.DefaultConnectTimeout, amqpclient.ConnectTimeout(cfg))
	assert.Equal(t, amqpclient.DefaultHeartbeat, amqpclient.Heartbeat(cfg))
	assert.Equal(t, amqpclient.DefaultReconnectInterval, amqpclient.ReconnectInterval(cfg))

	_, amqpCfg, err := amqpclient.Settings(cfg)
	require.NoError(t, err)
	assert.Equal(t, "/", amqpCfg.Vhost)
	assert.Equal(t, 10*time.Second, amqpCfg.Heartbeat)
}

func TestConfigKeepsSetValues(t *testing.T) {
	t.Parallel()

	cfg := minimal()
	cfg.Vhost = "orders"
	cfg.ConnectTimeout = 3 * time.Second
	cfg.Heartbeat = time.Second
	cfg.ReconnectInterval = 250 * time.Millisecond

	require.NoError(t, configvalidator.Validate(&cfg))
	assert.Equal(t, 3*time.Second, amqpclient.ConnectTimeout(cfg))
	assert.Equal(t, time.Second, amqpclient.Heartbeat(cfg))
	assert.Equal(t, 250*time.Millisecond, amqpclient.ReconnectInterval(cfg))

	_, amqpCfg, err := amqpclient.Settings(cfg)
	require.NoError(t, err)
	assert.Equal(t, "orders", amqpCfg.Vhost)
	assert.Equal(t, time.Second, amqpCfg.Heartbeat)
}

func TestConfigRejectsEachInvalidKey(t *testing.T) {
	t.Parallel()

	ca := configvalue.Literal(newAuthority(t).pem)

	tests := []struct {
		name   string
		modify func(*amqpclient.Config)
		key    string
		is     error
	}{
		{"no addresses", func(c *amqpclient.Config) { c.Addrs = nil }, "addrs", nil},
		{"no user", func(c *amqpclient.Config) { c.User = "" }, "user", nil},
		{
			"negative connect timeout",
			func(c *amqpclient.Config) { c.ConnectTimeout = -time.Second },
			"connect_timeout",
			nil,
		},
		{"negative heartbeat", func(c *amqpclient.Config) { c.Heartbeat = -time.Second }, "heartbeat", nil},
		{"heartbeat under 1s", func(c *amqpclient.Config) { c.Heartbeat = 500 * time.Millisecond }, "heartbeat", nil},
		{
			"negative reconnect interval",
			func(c *amqpclient.Config) { c.ReconnectInterval = -time.Second },
			"reconnect_interval",
			nil,
		},
		{
			"several addresses with an IP and a CA",
			func(c *amqpclient.Config) {
				c.Addrs = []string{"broker-a.internal:5671", "10.0.0.2:5671"}
				c.TLS = tlsconfig.ClientConfig{Enabled: true, CA: ca}
			},
			"tls.server_name",
			amqpclient.ErrServerNameRequired,
		},
		{
			"an incomplete key pair",
			func(c *amqpclient.Config) {
				c.TLS = tlsconfig.ClientConfig{Enabled: true, Cert: configvalue.Literal([]byte("cert"))}
			},
			"tls",
			tlsconfig.ErrIncompleteKeyPair,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := minimal()
			tt.modify(&cfg)

			err := configvalidator.Validate(&cfg)

			require.Error(t, err)
			assert.Equal(t, []string{tt.key}, keys(t, err))

			if tt.is != nil {
				require.ErrorIs(t, err, tt.is)
			}
		})
	}
}

func TestConfigServerNameRule(t *testing.T) {
	t.Parallel()

	ca := configvalue.Literal(newAuthority(t).pem)

	tests := []struct {
		name  string
		addrs []string
		tls   tlsconfig.ClientConfig
	}{
		{"one IP address with a CA", []string{"10.0.0.1:5671"}, tlsconfig.ClientConfig{Enabled: true, CA: ca}},
		{
			"several host names with a CA",
			[]string{"broker-a.internal:5671", "broker-b.internal:5671"},
			tlsconfig.ClientConfig{Enabled: true, CA: ca},
		},
		{
			"several IP addresses with a CA and a server name",
			[]string{"10.0.0.1:5671", "10.0.0.2:5671"},
			tlsconfig.ClientConfig{Enabled: true, CA: ca, ServerName: "broker.internal"},
		},
		{
			"several IP addresses with the system roots",
			[]string{"10.0.0.1:5671", "10.0.0.2:5671"},
			tlsconfig.ClientConfig{Enabled: true},
		},
		{
			"several IP addresses with a CA and verification skipped",
			[]string{"10.0.0.1:5671", "10.0.0.2:5671"},
			tlsconfig.ClientConfig{Enabled: true, CA: ca, InsecureSkipVerify: true},
		},
		{
			"several IP addresses without TLS",
			[]string{"10.0.0.1:5672", "10.0.0.2:5672"},
			tlsconfig.ClientConfig{CA: ca},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := minimal()
			cfg.Addrs = tt.addrs
			cfg.TLS = tt.tls

			assert.NoError(t, configvalidator.Validate(&cfg))
		})
	}
}

func TestConfigAddresses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		addr  string
		valid bool
	}{
		{"broker.internal:5672", true},
		{"10.0.0.1:5672", true},
		{"[::1]:5672", true},
		{"broker.internal:1", true},
		{"broker.internal:65535", true},
		{"fd00::10:5672", false},
		{":5672", false},
		{"host", false},
		{"broker.internal:0", false},
		{"broker.internal:65536", false},
		{"broker.internal:amqp", false},
		{"[127.0.0.1]:5672", false},
		{"[broker.internal]:5672", false},
		{"rabbit :5672", false},
		{"rab|bit:5672", false},
		{"rabbit/x:5672", false},
	}

	for _, tt := range tests {
		t.Run(tt.addr, func(t *testing.T) {
			t.Parallel()

			cfg := minimal()
			cfg.Addrs = []string{"broker.internal:5672", tt.addr}

			err := configvalidator.Validate(&cfg)

			if tt.valid {
				assert.NoError(t, err)

				return
			}

			require.ErrorIs(t, err, amqpclient.ErrInvalidAddress)
			assert.Equal(t, []string{"addrs[1]"}, keys(t, err))
		})
	}
}

func TestConfigReportsEveryProblemAtOnce(t *testing.T) {
	t.Parallel()

	cfg := amqpclient.Config{Heartbeat: -time.Second, ConnectTimeout: -time.Second}

	err := configvalidator.Validate(&cfg)

	require.Error(t, err)
	assert.ElementsMatch(t, []string{"addrs", "user", "heartbeat", "connect_timeout"}, keys(t, err))
}
