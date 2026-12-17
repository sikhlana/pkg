package redisclient_test

import (
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/redis/redisclient"
)

// The logger go-redis takes is process-wide, so the logger tests can't run in parallel.

func TestInstallLoggerForwardsToTheLatestStillInstalled(t *testing.T) {
	var first, second syncBuffer

	uninstallFirst := redisclient.InstallLogger(slog.New(slog.NewTextHandler(&first, nil)))
	defer uninstallFirst()

	uninstallSecond := redisclient.InstallLogger(slog.New(slog.NewTextHandler(&second, nil)))

	redisclient.Logf(t.Context(), "to %s", "second")
	uninstallSecond()
	uninstallSecond()
	redisclient.Logf(t.Context(), "to %s", "first")

	assert.Contains(t, second.String(), `msg="redis client" text="to second"`)
	assert.Contains(t, second.String(), "level=WARN")
	assert.NotContains(t, second.String(), "to first")
	assert.Contains(t, first.String(), `text="to first"`)
	assert.NotContains(t, first.String(), "to second")
}

func TestModuleRoutesGoRedisLogWhileTheAppRuns(t *testing.T) {
	var buf syncBuffer

	var p redisclient.Provider

	app := fxtest.New(t,
		redisclient.Module,
		fx.Supply(slog.New(slog.NewTextHandler(&buf, nil))),
		fx.Populate(&p),
	)
	app.RequireStart()

	spec := redisclient.Spec{
		Config: redisclient.Config{
			Topology: redisclient.Topology{Addrs: []string{"127.0.0.1:" + strconv.Itoa(closedPort(t))}},
		},
		ConnectTimeout: time.Second,
	}

	// go-redis logs its failed dials itself, beside the error the command returns.
	running, err := p(spec)
	require.NoError(t, err)
	require.Error(t, running.Ping(t.Context()).Err())
	require.NoError(t, running.Close())

	assert.Eventually(t, func() bool {
		return strings.Contains(buf.String(), `msg="redis client"`)
	}, 5*time.Second, 10*time.Millisecond, "a go-redis line reaches the app's logger")

	app.RequireStop()

	before := buf.String()

	stopped, err := p(spec)
	require.NoError(t, err)
	require.Error(t, stopped.Ping(t.Context()).Err())
	require.NoError(t, stopped.Close())

	assert.Never(t, func() bool {
		return buf.String() != before
	}, 500*time.Millisecond, 50*time.Millisecond, "after stop, go-redis lines no longer reach the app's logger")
}
