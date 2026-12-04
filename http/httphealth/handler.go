package httphealth

import (
	"io"
	"net/http"

	"go.uber.org/fx"
)

// Handler serves the probes: GET /healthz answers 200 without running any check, and GET /readyz runs every check and
// answers 200 when all pass, 503 when any fails or runs out of time, with a JSON body. Paths are relative to wherever
// it's mounted, so under http.StripPrefix("/health", h) it answers /health/healthz and /health/readyz.
type Handler struct {
	mux       *http.ServeMux
	readiness http.Handler
}

// HandlerParams is NewHandler's input.
type HandlerParams struct {
	fx.In

	Checker *Checker
}

// NewHandler returns a Handler measuring readiness through p.Checker.
func NewHandler(p HandlerParams) *Handler {
	h := &Handler{mux: http.NewServeMux(), readiness: p.Checker.health.Handler()}

	h.mux.Handle("GET /healthz", h.Liveness())
	h.mux.Handle("GET /readyz", h.readiness)

	return h
}

// ServeHTTP serves /healthz and /readyz, and a 404 for any other path.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

// Liveness returns the liveness probe on its own, answering 200 to any request it's handed, for an app that serves it
// at an exact path.
func (*Handler) Liveness() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "OK")
	})
}

// Readiness returns the readiness probe on its own, measuring readiness on every request it's handed, for an app that
// serves it at an exact path.
func (h *Handler) Readiness() http.Handler {
	return h.readiness
}
