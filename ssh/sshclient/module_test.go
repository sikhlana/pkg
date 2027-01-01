package sshclient_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/ssh/sshclient"
)

func TestModuleProvidesTheProvider(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	spec := s.spec(t)
	spec.Config.KnownHostsFile = ""
	spec.Config.InsecureIgnoreHostKey = true

	var records logs

	for name, options := range map[string]fx.Option{
		"with a logger":    fx.Supply(records.logger()),
		"without a logger": fx.Options(),
	} {
		var provider sshclient.Provider

		app := fxtest.New(t, sshclient.Module, options, fx.Populate(&provider))
		app.RequireStart()

		client, err := provider(t.Context(), spec)
		require.NoError(t, err, name)
		require.NoError(t, client.Close(), name)

		app.RequireStop()
	}

	require.Len(t, records.warnings(t, "ssh host key not checked"), 1, "only the app with a logger logs")
}
