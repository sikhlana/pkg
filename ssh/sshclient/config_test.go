package sshclient_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configloader"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/ssh/sshclient"
)

// app is an application's config with a client's section.
type app struct {
	Bastion sshclient.Config `mapstructure:"bastion"`
}

// minimal returns a Config with only what's required set. None of its files exist.
func minimal() sshclient.Config {
	return sshclient.Config{
		Addrs:          []string{"bastion.test:22"},
		User:           "deploy",
		Key:            configvalue.Literal([]byte("not read")),
		KnownHostsFile: "/nonexistent/known_hosts",
	}
}

// problems returns the key of each problem in err with what it reports.
func problems(t *testing.T, err error) map[string]error {
	t.Helper()

	errs, ok := errors.AsType[configvalidator.Errors](err)
	require.True(t, ok, "%v", err)

	found := map[string]error{}

	for _, e := range errs {
		violation, isViolation := errors.AsType[*configvalidator.Error](e)
		require.True(t, isViolation)

		found[violation.Key] = violation.Err
	}

	require.Len(t, found, len(errs), "one problem per key")

	return found
}

func TestConfigNeedsOnlyWhatsRequiredAndReadsNoFile(t *testing.T) {
	t.Parallel()

	cfg := minimal()
	require.NoError(t, configvalidator.Validate(&cfg))

	cfg.Key = configvalue.Bytes{}
	cfg.AgentSocketPath = "/nonexistent/agent.sock"
	require.NoError(t, configvalidator.Validate(&cfg), "an agent instead of a key")

	cfg = minimal()
	cfg.Passphrase = configvalue.Literal("hunter2")
	cfg.AgentSocketPath = "/nonexistent/agent.sock"
	require.NoError(t, configvalidator.Validate(&cfg), "both, with a passphrase")

	cfg = minimal()
	cfg.KnownHostsFile = ""
	cfg.InsecureIgnoreHostKey = true
	require.NoError(t, configvalidator.Validate(&cfg), "host key checks turned off")
}

func TestConfigReportsEveryProblemAtOnce(t *testing.T) {
	t.Parallel()

	var cfg sshclient.Config

	found := problems(t, configvalidator.Validate(&cfg))

	require.Len(t, found, 4)
	require.ErrorIs(t, found["key"], sshclient.ErrNoCredentials)

	for _, key := range []string{"addrs", "user", "known_hosts_file"} {
		rule, ok := errors.AsType[*configvalidator.RuleError](found[key])
		require.True(t, ok, key)
		assert.Equal(t, "required", rule.Tag, key)
	}
}

func TestConfigRejectsWhatDoesntFitTogether(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		change func(cfg *sshclient.Config)
		key    string
		want   error
	}{
		"a passphrase with only an agent": {
			change: func(cfg *sshclient.Config) {
				cfg.Key = configvalue.Bytes{}
				cfg.Passphrase = configvalue.Literal("hunter2")
				cfg.AgentSocketPath = "/run/agent.sock"
			},
			key:  "passphrase",
			want: sshclient.ErrPassphraseWithoutKey,
		},
		"a known hosts file that would go unread": {
			change: func(cfg *sshclient.Config) { cfg.InsecureIgnoreHostKey = true },
			key:    "known_hosts_file",
			want:   sshclient.ErrKnownHostsUnused,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg := minimal()
			tt.change(&cfg)

			found := problems(t, configvalidator.Validate(&cfg))

			require.Len(t, found, 1)
			require.ErrorIs(t, found[tt.key], tt.want)
		})
	}
}

func TestConfigAddresses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		addr  string
		valid bool
	}{
		{"bastion.test:22", true},
		{"10.0.0.1:2222", true},
		{"[::1]:22", true},
		{"[fe80::1%eth0]:22", true},
		{"bastion.test:1", true},
		{"bastion.test:65535", true},
		{"bastion.test", false},
		{"bastion.test:", false},
		{":22", false},
		{"", false},
		{"fd00::10:22", false},
		{"bastion.test:0", false},
		{"bastion.test:65536", false},
		{"bastion.test:-1", false},
		{"bastion.test:ssh", false},
	}

	for _, tt := range tests {
		t.Run(tt.addr, func(t *testing.T) {
			t.Parallel()

			cfg := minimal()
			cfg.Addrs = []string{tt.addr}

			err := configvalidator.Validate(&cfg)

			if tt.valid {
				require.NoError(t, err)

				return
			}

			found := problems(t, err)

			require.Len(t, found, 1)
			require.ErrorIs(t, found["addrs[0]"], sshclient.ErrInvalidAddress)
		})
	}
}

func TestConfigLoadsFromAFile(t *testing.T) {
	t.Parallel()

	path := writeFile(t, "config.toml", `
[bastion]
addrs = ["bastion-a.test:22", "[fd00::10]:2222"]
user = "deploy"
key = "file:///run/secrets/bastion/key"
passphrase = "hunter2"
agent_socket_path = "/run/agent.sock"
known_hosts_file = "/etc/ssh/known_hosts"
`)

	cfg, err := configloader.Load(configloader.Options[app]{Name: "sshclienttest", Filename: path})
	require.NoError(t, err)

	key, ok := cfg.Bastion.Key.Path()
	assert.True(t, ok)
	assert.Equal(t, "/run/secrets/bastion/key", key)
	assert.Equal(t, []string{"bastion-a.test:22", "[fd00::10]:2222"}, cfg.Bastion.Addrs)
	assert.Equal(t, "deploy", cfg.Bastion.User)
	assert.True(t, cfg.Bastion.Passphrase.IsSet())
	assert.Equal(t, "/run/agent.sock", cfg.Bastion.AgentSocketPath)
	assert.Equal(t, "/etc/ssh/known_hosts", cfg.Bastion.KnownHostsFile)
	assert.False(t, cfg.Bastion.InsecureIgnoreHostKey)

	path = writeFile(t, "config.toml", `
[bastion]
addrs = ["localhost:2222"]
user = "deploy"
agent_socket_path = "/run/agent.sock"
insecure_ignore_host_key = true
`)

	cfg, err = configloader.Load(configloader.Options[app]{Name: "sshclienttest", Filename: path})
	require.NoError(t, err)
	assert.True(t, cfg.Bastion.InsecureIgnoreHostKey)
}

func TestSettingsArentOperatorConfig(t *testing.T) {
	t.Parallel()

	for _, key := range []string{"connect_timeout", "keep_alive_interval"} {
		path := writeFile(t, "config.toml", `
[bastion]
addrs = ["bastion.test:22"]
user = "deploy"
agent_socket_path = "/run/agent.sock"
known_hosts_file = "/etc/ssh/known_hosts"
`+key+` = "5s"
`)

		_, err := configloader.Load(configloader.Options[app]{Name: "sshclienttest", Filename: path})

		require.ErrorIs(t, err, configloader.ErrUnknownKeys)
		require.ErrorContains(t, err, "bastion."+key)
	}
}
