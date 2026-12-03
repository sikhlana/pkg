package httprouter_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpproblem"
	"github.com/sikhlana/pkg/http/httprouter"
	"github.com/sikhlana/pkg/http/httpserver"
	"github.com/sikhlana/pkg/kernelrun"
)

// validationError is an error shaping its own problem: a status, a code and per-field errors.
type validationError struct{}

func (validationError) Error() string   { return "validation failed" }
func (validationError) StatusCode() int { return http.StatusBadRequest }
func (validationError) Code() string    { return "validation_failed" }
func (validationError) Extensions() map[string]any {
	return map[string]any{"errors": map[string]any{"name": "is required"}}
}

// shapedError provides a code, a detail and extension members, but no status.
type shapedError struct {
	detail string
}

func (e shapedError) Error() string  { return "shaped" }
func (shapedError) Code() string     { return "validation_failed" }
func (e shapedError) Detail() string { return e.detail }
func (shapedError) Extensions() map[string]any {
	return map[string]any{"errors": map[string]any{"name": "is required"}}
}

// region is an extractor adding region.
func region(context.Context) map[string]any {
	return map[string]any{"region": "eu"}
}

// members decodes a problem body into its members.
func members(t *testing.T, body []byte) map[string]any {
	t.Helper()

	var m map[string]any

	require.NoError(t, json.Unmarshal(body, &m))

	return m
}

// extracting builds a router for handlers through a Provider with extractors and no fx.
func extracting(t *testing.T, extractors []httpproblem.Extractor, handlers ...httprouter.Handler) *echo.Echo {
	t.Helper()

	e, err := httprouter.NewProvider(httprouter.ProviderParams{
		Logger:     slog.New(slog.DiscardHandler),
		Extractors: extractors,
	})(plain(), handlers)
	require.NoError(t, err)

	return e
}

func TestProblemCodeAndInstance(t *testing.T) {
	t.Parallel()

	w := do(router(t, plain()), request(t, http.MethodGet, "/orders/123", ""))

	requireProblem(t, w, http.StatusNotFound)

	m := members(t, w.Body.Bytes())

	assert.Equal(t, "not_found", m["code"])
	assert.Equal(t, "/orders/123", m["instance"])
}

func TestProblemFromAnErrorShapingIt(t *testing.T) {
	t.Parallel()

	w := do(router(t, plain(), failing("/orders", validationError{})), request(t, http.MethodGet, "/orders", ""))

	requireProblem(t, w, http.StatusBadRequest)

	m := members(t, w.Body.Bytes())

	assert.Equal(t, "validation_failed", m["code"])
	assert.Equal(t, map[string]any{"name": "is required"}, m["errors"])
}

func TestProblemFromEchosProblemError(t *testing.T) {
	t.Parallel()

	err := &echo.ProblemError{
		Status: http.StatusUnprocessableEntity,
		Type:   "https://example.com/problems/stale",
		Detail: "the order changed since you read it",
	}

	w := do(router(t, plain(), failing("/orders", err)), request(t, http.MethodGet, "/orders", ""))

	p := requireProblem(t, w, http.StatusUnprocessableEntity)
	m := members(t, w.Body.Bytes())

	assert.Equal(t, "https://example.com/problems/stale", p.Type)
	assert.Equal(t, "the order changed since you read it", p.Detail)
	assert.Equal(t, "Unprocessable Entity", p.Title)
	assert.Equal(t, "unprocessable_entity", m["code"])
	assert.Equal(t, "/orders", m["instance"])
}

func TestProblemFromAWrappedProblemError(t *testing.T) {
	t.Parallel()

	err := fmt.Errorf("loading order: %w", &echo.ProblemError{Status: http.StatusConflict, Instance: "/orders/1"})

	w := do(router(t, plain(), failing("/orders", err)), request(t, http.MethodGet, "/orders", ""))

	p := requireProblem(t, w, http.StatusConflict)

	assert.Equal(t, "about:blank", p.Type)
	assert.Equal(t, "Conflict", p.Title)
	assert.Equal(t, "/orders/1", members(t, w.Body.Bytes())["instance"])
}

func TestProblemFromANilProblemErrorer(t *testing.T) {
	t.Parallel()

	w := do(router(t, plain(), failing("/orders", nilProblemError{})), request(t, http.MethodGet, "/orders", ""))

	requireProblem(t, w, http.StatusInternalServerError)
}

// nilProblemError is a ProblemErrorer returning no problem.
type nilProblemError struct{}

func (nilProblemError) Error() string                    { return "no problem" }
func (nilProblemError) ProblemError() *echo.ProblemError { return nil }

func TestProblemFromAnHTTPErrorWrappingAShapedError(t *testing.T) {
	t.Parallel()

	err := echo.NewHTTPError(http.StatusBadRequest, "invalid request").Wrap(shapedError{detail: "ignored"})

	w := do(router(t, plain(), failing("/orders", err)), request(t, http.MethodGet, "/orders", ""))

	p := requireProblem(t, w, http.StatusBadRequest)
	m := members(t, w.Body.Bytes())

	assert.Equal(t, "invalid request", p.Detail)
	assert.Equal(t, "validation_failed", m["code"])
	assert.Equal(t, map[string]any{"name": "is required"}, m["errors"])
}

func TestProblemFromAnHTTPErrorWithoutAMessage(t *testing.T) {
	t.Parallel()

	err := echo.NewHTTPError(http.StatusBadRequest, "").Wrap(shapedError{detail: "name is required"})

	w := do(router(t, plain(), failing("/orders", err)), request(t, http.MethodGet, "/orders", ""))

	p := requireProblem(t, w, http.StatusBadRequest)

	assert.Equal(t, "name is required", p.Detail)
}

func TestStandaloneRouterTakesExtractors(t *testing.T) {
	t.Parallel()

	w := do(extracting(t, []httpproblem.Extractor{region}), request(t, http.MethodGet, "/missing", ""))

	requireProblem(t, w, http.StatusNotFound)
	assert.Equal(t, "eu", members(t, w.Body.Bytes())["region"])
}

func TestStandaloneRouterWithoutExtractors(t *testing.T) {
	t.Parallel()

	w := do(extracting(t, nil), request(t, http.MethodGet, "/missing", ""))

	requireProblem(t, w, http.StatusNotFound)
	assert.ElementsMatch(t,
		[]string{"type", "code", "title", "status", "instance"},
		slices.Collect(maps.Keys(members(t, w.Body.Bytes()))),
	)
}

func TestProblemExtractorReachesEveryServer(t *testing.T) {
	t.Parallel()

	var api, admin response

	probe := kernelrun.ProvideRunner("probe", func(s servers) kernelrun.Func {
		return func(ctx context.Context) error {
			var err error

			if api, err = fetch(ctx, s.API, http.MethodGet, "/missing", "", nil); err != nil {
				return err
			}

			admin, err = fetch(ctx, s.Admin, http.MethodGet, "/missing", "", nil)

			return err
		}
	})

	require.NoError(t, kernelrun.Run(t.Context(), kernelrun.Options{StopTimeout: 5 * time.Second},
		modules(),
		httprouter.ProvideServer("api", plain),
		httprouter.ProvideServer("admin", plain),
		httpserver.ProvideRunner("api"),
		httpserver.ProvideRunner("admin"),
		httpproblem.ProvideExtractor(func() httpproblem.Extractor { return region }),
		probe,
	))

	for _, resp := range []response{api, admin} {
		assert.Equal(t, http.StatusNotFound, resp.Status)
		assert.Equal(t, "eu", members(t, []byte(resp.Body))["region"])
	}
}
