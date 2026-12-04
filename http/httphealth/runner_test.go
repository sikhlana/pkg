package httphealth_test

import (
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/sikhlana/pkg/http/httphealth"
)

func TestRunnerNotOptedInBuildsNothing(t *testing.T) {
	t.Parallel()

	db := &toggle{}

	// No Config is supplied: building the health server would fail startup.
	err := run(t.Context(),
		httphealth.Module,
		httphealth.ProvideCheck("db", func() httphealth.CheckFunc { return db.check }),
		idle,
	)

	require.NoError(t, err)
	assert.Zero(t, db.runs(), "no check ran")
}

func TestRunnerBindFailureFailsStartup(t *testing.T) {
	t.Parallel()

	var lc net.ListenConfig

	taken, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = taken.Close() })

	port := taken.Addr().(*net.TCPAddr).Port

	err = run(t.Context(),
		httphealth.Module,
		fx.Supply(httphealth.Config{Host: "127.0.0.1", Port: port}),
		httphealth.ProvideRunner(),
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), taken.Addr().String())
}

func TestRunnerAnswersOnceStarted(t *testing.T) {
	t.Parallel()

	s, cancel, result := background(t, true, httphealth.Module, fx.Supply(healthConfig()), httphealth.ProvideRunner())

	status, body, err := fetch(t.Context(), s.Health.Addr(), "/healthz")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "OK", body)

	status, _ = fetchReady(t, s.Health.Addr(), "/readyz")
	assert.Equal(t, http.StatusOK, status)

	cancel()
	require.NoError(t, waitFor(t, result))
}

func TestRunnerDrainsAtOnceWhenNothingElseRuns(t *testing.T) {
	t.Parallel()

	s, cancel, result := background(t, true, httphealth.Module, fx.Supply(healthConfig()), httphealth.ProvideRunner())

	stopped := time.Now()

	cancel()

	require.NoError(t, waitFor(t, result))
	assert.Less(t, time.Since(stopped), 500*time.Millisecond)

	_, _, err := fetch(t.Context(), s.Health.Addr(), "/healthz")
	assert.Error(t, err, "the health server stopped accepting")
}
