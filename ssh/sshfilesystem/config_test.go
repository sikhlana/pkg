package sshfilesystem_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/ssh/sshclient"
	"go.saifmahmud.name/pkg/ssh/sshfilesystem"
)

// minimal returns a Config with only what's required set. None of its files exist, and nothing answers at its address.
func minimal() sshfilesystem.Config {
	return sshfilesystem.Config{
		Root: "uploads",
		Client: sshclient.Config{
			Addrs:          []string{"files.test:22"},
			User:           "deploy",
			Key:            configvalue.Literal([]byte("not read")),
			KnownHostsFile: "/nonexistent/known_hosts",
		},
	}
}

// keys returns the key of each problem in err.
func keys(t *testing.T, err error) []string {
	t.Helper()

	errs, ok := errors.AsType[configvalidator.Errors](err)
	require.True(t, ok, "%v", err)

	found := make([]string, 0, len(errs))

	for _, e := range errs {
		problem, isProblem := errors.AsType[*configvalidator.Error](e)
		require.True(t, isProblem)

		found = append(found, problem.Key)
	}

	return found
}

func TestConfigNeedsARootAndAClient(t *testing.T) {
	t.Parallel()

	cfg := minimal()
	require.NoError(t, configvalidator.Validate(&cfg))

	cfg.Root = ""
	cfg.Client.User = ""
	assert.ElementsMatch(t, []string{"root", "client.user"}, keys(t, configvalidator.Validate(&cfg)))
}

func TestNewReportsEveryProblem(t *testing.T) {
	t.Parallel()

	_, err := sshfilesystem.New("uploads", sshfilesystem.Config{}, sshfilesystem.Settings{}, sshfilesystem.Params{})
	assert.ElementsMatch(
		t,
		[]string{"root", "client.addrs", "client.user", "client.key", "client.known_hosts_file"},
		keys(t, err),
	)
}

func TestNewRefusesANegativeSetting(t *testing.T) {
	t.Parallel()

	for field, settings := range map[string]sshclient.Settings{
		"Settings.ConnectTimeout":    {ConnectTimeout: -time.Second},
		"Settings.KeepAliveInterval": {KeepAliveInterval: -time.Second},
	} {
		_, err := sshfilesystem.New(
			"uploads",
			minimal(),
			sshfilesystem.Settings{Settings: settings},
			sshfilesystem.Params{},
		)
		require.ErrorContains(t, err, field)
	}
}
