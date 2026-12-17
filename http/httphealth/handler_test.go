package httphealth_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httphealth"
	"go.saifmahmud.name/pkg/http/httpserver"
)

func TestHandlerLivenessRunsNoCheck(t *testing.T) {
	t.Parallel()

	db := &toggle{err: errors.New("connection refused")}
	h := handler(t, httphealth.Check{Name: "db", CheckFunc: db.check})

	status, body := serve(t, h, "/healthz")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "OK", body)
	assert.Zero(t, db.runs(), "liveness ran no check")
}

func TestHandlerLivenessWhileTheAppDrains(t *testing.T) {
	t.Parallel()

	api := built(t, httpserver.Settings{DrainDelay: time.Second})
	h := httphealth.NewHandler(httphealth.HandlerParams{Checker: running(t, "api", api)})

	ctx, cancel := context.WithCancel(t.Context())
	done := serveIn(ctx, api)

	require.Eventually(t, func() bool { return api.Ready() == nil }, 5*time.Second, time.Millisecond)

	cancel()

	require.Eventually(t, func() bool { return errors.Is(api.Ready(), httpserver.ErrDraining) },
		5*time.Second, time.Millisecond)

	status, _ := serve(t, h, "/healthz")
	assert.Equal(t, http.StatusOK, status)

	require.NoError(t, waitFor(t, done))
}

func TestHandlerReadinessEveryCheckPasses(t *testing.T) {
	t.Parallel()

	c, err := httphealth.New(httphealth.Params{
		Checks: []httphealth.Check{
			{Name: "db", CheckFunc: passing},
			{Name: "cache", CheckFunc: passing},
		},
		ComponentName:    "notary",
		ComponentVersion: "1.4.0",
	})
	require.NoError(t, err)

	before := time.Now()
	status, body := ready(t, httphealth.NewHandler(httphealth.HandlerParams{Checker: c}), "/readyz")

	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "OK", body.Status)
	assert.Empty(t, body.Failures)
	assert.WithinDuration(t, before, body.Timestamp, time.Second)
	require.NotNil(t, body.System, "system information")
	assert.NotEmpty(t, body.System.Version)
	assert.Positive(t, body.System.GoroutinesCount)
	assert.Equal(t, "notary", body.Component.Name)
	assert.Equal(t, "1.4.0", body.Component.Version)
}

func TestHandlerReadinessOneCheckFails(t *testing.T) {
	t.Parallel()

	h := handler(t,
		httphealth.Check{Name: "db", CheckFunc: (&toggle{err: errors.New("connection refused")}).check},
		httphealth.Check{Name: "cache", CheckFunc: passing},
	)

	status, body := ready(t, h, "/readyz")
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Equal(t, "Unavailable", body.Status)
	assert.Equal(t, map[string]string{"db": "connection refused"}, body.Failures)
}

func TestHandlerReadinessRunsChecksOnEveryRequest(t *testing.T) {
	t.Parallel()

	db := &toggle{err: errors.New("connection refused")}
	h := handler(t, httphealth.Check{Name: "db", CheckFunc: db.check})

	status, _ := serve(t, h, "/readyz")
	assert.Equal(t, http.StatusServiceUnavailable, status)

	db.set(nil)

	status, _ = serve(t, h, "/readyz")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, 2, db.runs())
}

func TestHandlerAnswersOtherPathsWithA404(t *testing.T) {
	t.Parallel()

	status, _ := serve(t, handler(t), "/other")
	assert.Equal(t, http.StatusNotFound, status)
}

func TestHandlerMountsUnderAPrefix(t *testing.T) {
	t.Parallel()

	db := &toggle{err: errors.New("connection refused")}
	h := handler(t, httphealth.Check{Name: "db", CheckFunc: db.check})
	mux := http.StripPrefix("/health", h)

	status, body := serve(t, mux, "/health/healthz")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "OK", body)

	status, r := ready(t, mux, "/health/readyz")
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Equal(t, map[string]string{"db": "connection refused"}, r.Failures)

	db.set(nil)

	direct, _ := serve(t, h, "/readyz")
	viaMount, _ := serve(t, mux, "/health/readyz")
	assert.Equal(t, http.StatusOK, direct)
	assert.Equal(t, direct, viaMount, "the same checker answers both")
}

func TestHandlerProbesAtExactPaths(t *testing.T) {
	t.Parallel()

	db := &toggle{err: errors.New("connection refused")}
	h := handler(t, httphealth.Check{Name: "db", CheckFunc: db.check})

	mux := http.NewServeMux()
	mux.Handle("GET /live", h.Liveness())
	mux.Handle("GET /ready", h.Readiness())

	status, body := serve(t, mux, "/live")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "OK", body)
	assert.Zero(t, db.runs())

	status, r := ready(t, mux, "/ready")
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Equal(t, map[string]string{"db": "connection refused"}, r.Failures)
}
