package httphealth_test

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/sikhlana/pkg/http/httphealth"
	"github.com/sikhlana/pkg/http/httpserver"
)

func TestRunHealthServerStopsLast(t *testing.T) {
	t.Parallel()

	const delay = 2 * time.Second

	s, cancel, result := background(t, true,
		httpserver.Module,
		httphealth.Module,
		fx.Supply(discard, healthConfig()),
		provide("api"),
		drainDelay(delay),
		httpserver.ProvideRunner("api"),
		httphealth.ProvideRunner(),
	)

	require.Eventually(t, func() bool {
		status, _ := fetchReady(t, s.Health.Addr(), "/readyz")

		return status == http.StatusOK
	}, 5*time.Second, 10*time.Millisecond, "ready once api serves")

	apiDone := closedAt(s.API)
	healthDone := closedAt(s.Health)

	cancel()
	time.Sleep(delay / 2)

	status, body := fetchReady(t, s.Health.Addr(), "/readyz")
	assert.Equal(t, http.StatusServiceUnavailable, status, "the health server answers through api's drain")
	assert.Equal(t, map[string]string{"httpserver:api": httpserver.ErrDraining.Error()}, body.Failures)

	got, _, err := fetch(t.Context(), s.API.Addr(), "/")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, got, "api still accepts within its delay")

	require.NoError(t, waitFor(t, result))

	apiAt, healthAt := waitFor(t, apiDone), waitFor(t, healthDone)
	assert.False(t, healthAt.Before(apiAt), "the health server was done only after api")

	_, _, err = fetch(t.Context(), s.Health.Addr(), "/healthz")
	assert.Error(t, err, "the health server drained once api was done")
}

func TestRunProbesOnAServerTheCommandRuns(t *testing.T) {
	t.Parallel()

	const delay = time.Second

	// Without the health server: no Config is supplied, so building it would fail startup.
	s, cancel, result := background(t, false,
		httpserver.Module,
		httphealth.Module,
		fx.Supply(discard),
		mounted("internal"),
		drainDelay(delay),
		httpserver.ProvideRunner("internal"),
	)

	require.Eventually(t, func() bool {
		status, _ := fetchReady(t, s.Internal.Addr(), "/health/readyz")

		return status == http.StatusOK
	}, 5*time.Second, 10*time.Millisecond, "ready once internal serves")

	status, body, err := fetch(t.Context(), s.Internal.Addr(), "/health/healthz")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "OK", body)

	cancel()

	require.Eventually(t, func() bool { return errors.Is(s.Internal.Ready(), httpserver.ErrDraining) },
		5*time.Second, time.Millisecond)

	got, r := fetchReady(t, s.Internal.Addr(), "/health/readyz")
	assert.Equal(t, http.StatusServiceUnavailable, got, "internal answers 503 through its drain delay")
	assert.Equal(t, map[string]string{"httpserver:internal": httpserver.ErrDraining.Error()}, r.Failures)

	require.NoError(t, waitFor(t, result))
}

func TestRunProbesAlongsideTheHealthServer(t *testing.T) {
	t.Parallel()

	db := &toggle{}

	s, cancel, result := background(t, true,
		httpserver.Module,
		httphealth.Module,
		fx.Supply(discard, healthConfig()),
		mounted("internal"),
		httpserver.ProvideRunner("internal"),
		httphealth.ProvideRunner(),
		httphealth.ProvideCheck("db", func() httphealth.CheckFunc { return db.check }),
	)

	require.Eventually(t, func() bool {
		status, _ := fetchReady(t, s.Health.Addr(), "/readyz")

		return status == http.StatusOK
	}, 5*time.Second, 10*time.Millisecond)

	status, _ := fetchReady(t, s.Internal.Addr(), "/health/readyz")
	assert.Equal(t, http.StatusOK, status, "both answer 200 for the same checks")

	db.set(errors.New("connection refused"))

	viaHealth, healthBody := fetchReady(t, s.Health.Addr(), "/readyz")
	viaMount, mountBody := fetchReady(t, s.Internal.Addr(), "/health/readyz")
	assert.Equal(t, http.StatusServiceUnavailable, viaHealth)
	assert.Equal(t, viaHealth, viaMount)
	assert.Equal(t, healthBody.Failures, mountBody.Failures)

	cancel()
	require.NoError(t, waitFor(t, result))
}
