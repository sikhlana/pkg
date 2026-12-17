package httprouter_test

import (
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configloader"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver"
)

// echoBody is a Handler serving POST /echo, reading the whole request body before answering 200.
var echoBody = route{method: http.MethodPost, path: "/echo", h: func(c *echo.Context) error {
	if _, err := io.Copy(io.Discard, c.Request().Body); err != nil {
		return err
	}

	return c.NoContent(http.StatusOK)
}}

func TestConfigReportsServerAndRouterProblemsTogether(t *testing.T) {
	t.Parallel()

	cfg := plain().Config
	cfg.ShutdownTimeout = -1
	cfg.CORS = httprouter.CORSConfig{Enabled: true}

	err := configvalidator.Validate(&cfg)
	require.ErrorIs(t, err, httpserver.ErrNegativeTimeout)
	require.ErrorIs(t, err, httprouter.ErrCORSNoOrigins)

	assert.Equal(t, map[string]error{
		"shutdown_timeout":   httpserver.ErrNegativeTimeout,
		"cors.allow_origins": httprouter.ErrCORSNoOrigins,
	}, byKey(t, err))
}

// loadAPI loads a config file holding contents, in format ext, whose api section is a router's.
func loadAPI(t *testing.T, ext, contents string) (httprouter.Config, error) {
	t.Helper()

	type app struct {
		API httprouter.Config `mapstructure:"api"`
	}

	path := filepath.Join(t.TempDir(), "config."+ext)
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))

	cfg, err := configloader.Load(configloader.Options[app]{Name: "httproutertest", Filename: path})

	return cfg.API, err
}

func TestConfigLoadsOneBlockForAServer(t *testing.T) {
	t.Parallel()

	cfg, err := loadAPI(t, "toml", `
[api]
host = "127.0.0.1"
port = 18080

[api.cors]
enabled = true
allow_origins = ["https://app.example.com"]
`)
	require.NoError(t, err)

	assert.Equal(t, 18080, cfg.Port)

	e := router(t, httprouter.Spec{Config: cfg}, echoBody)

	w := do(e, preflight(t, "/echo", "https://app.example.com"))
	assert.Equal(t, "https://app.example.com", w.Header().Get(echo.HeaderAccessControlAllowOrigin))
}

func TestSettingsAreNotConfigKeys(t *testing.T) {
	t.Parallel()

	moved := map[string]string{
		"body_limit":             "body_limit: 1MiB",
		"context_timeout":        "context_timeout: 1s",
		"read_timeout":           "read_timeout: 1s",
		"cors.allow_methods":     "cors:\n    allow_methods: [GET]",
		"cors.allow_headers":     "cors:\n    allow_headers: [X-Tenant]",
		"cors.allow_credentials": "cors:\n    allow_credentials: true",
		"cors.expose_headers":    "cors:\n    expose_headers: [X-Tenant]",
		"cors.max_age":           "cors:\n    max_age: 60",
		"csrf.enabled":           "csrf:\n    enabled: true",
		"csrf.token_length":      "csrf:\n    token_length: 16",
		"csrf.token_lookup":      "csrf:\n    token_lookup: header:X-CSRF-Token",
		"csrf.context_key":       "csrf:\n    context_key: token",
		"csrf.cookie_name":       "csrf:\n    cookie_name: _csrf",
		"csrf.cookie_path":       "csrf:\n    cookie_path: /",
		"csrf.cookie_max_age":    "csrf:\n    cookie_max_age: 60",
		"csrf.cookie_http_only":  "csrf:\n    cookie_http_only: true",
		"csrf.cookie_same_site":  "csrf:\n    cookie_same_site: lax",
	}

	for key, yaml := range moved {
		t.Run(key, func(t *testing.T) {
			t.Parallel()

			_, err := loadAPI(t, "yaml", "api:\n  "+yaml+"\n")
			require.ErrorIs(t, err, configloader.ErrUnknownKeys)
			assert.Contains(t, err.Error(), "api."+key)
		})
	}
}

func TestConfigValidatesEnabledCORS(t *testing.T) {
	t.Parallel()

	cfg := plain().Config
	cfg.CORS = httprouter.CORSConfig{Enabled: true}

	err := configvalidator.Validate(&cfg)
	require.ErrorIs(t, err, httprouter.ErrCORSNoOrigins)
	assert.Equal(t, map[string]error{"cors.allow_origins": httprouter.ErrCORSNoOrigins}, byKey(t, err))
}

func TestConfigIgnoresDisabledCORS(t *testing.T) {
	t.Parallel()

	spec := plain()
	spec.Config.CORS = httprouter.CORSConfig{AllowOrigins: []string{"*", "app.example.com"}}
	spec.CORS = httprouter.CORSSettings{AllowCredentials: true, MaxAge: -1}

	require.NoError(t, configvalidator.Validate(&spec.Config))

	e := router(t, spec, get("/x", "x"))

	w := do(e, preflight(t, "/x", "https://app.example.com"))
	assert.Empty(t, w.Header().Get(echo.HeaderAccessControlAllowOrigin))
}

// byKey returns the sentinel behind each violation in err, by its config key. A violation matching none of the
// package's sentinels maps to its own error.
func byKey(t *testing.T, err error) map[string]error {
	t.Helper()

	violations, ok := errors.AsType[configvalidator.Errors](err)
	require.True(t, ok, "not a configvalidator.Errors: %v", err)

	sentinels := []error{
		httpserver.ErrNegativeTimeout,
		httprouter.ErrCORSNoOrigins,
		httprouter.ErrCORSWildcardCredentials,
		httprouter.ErrInvalidOrigin,
		httprouter.ErrCSRFInvalidSameSite,
		httprouter.ErrCSRFSameSiteNoneRequiresSecure,
		httprouter.ErrCSRFInvalidTokenLookup,
	}

	got := make(map[string]error)

	for _, v := range violations {
		e, isError := errors.AsType[*configvalidator.Error](v)
		require.True(t, isError, "not a *configvalidator.Error: %v", v)

		got[e.Key] = e.Err

		for _, s := range sentinels {
			if errors.Is(e.Err, s) {
				got[e.Key] = s
			}
		}
	}

	return got
}

// preflight returns a CORS preflight request for a POST to target from origin.
func preflight(t *testing.T, target, origin string) *http.Request {
	t.Helper()

	req := request(t, http.MethodOptions, target, "")
	req.Header.Set(echo.HeaderOrigin, origin)
	req.Header.Set(echo.HeaderAccessControlRequestMethod, http.MethodPost)

	return req
}

func TestConfigRejectsMalformedOrigins(t *testing.T) {
	t.Parallel()

	for _, origin := range []string{"app.example.com", "https://app.example.com/path"} {
		t.Run("cors "+origin, func(t *testing.T) {
			t.Parallel()

			cfg := plain().Config
			cfg.CORS = httprouter.CORSConfig{Enabled: true, AllowOrigins: []string{origin}}

			err := configvalidator.Validate(&cfg)
			require.ErrorIs(t, err, httprouter.ErrInvalidOrigin)
			assert.Equal(t, map[string]error{"cors.allow_origins": httprouter.ErrInvalidOrigin}, byKey(t, err))
		})

		t.Run("csrf "+origin, func(t *testing.T) {
			t.Parallel()

			cfg := plain().Config
			cfg.CSRF = httprouter.CSRFConfig{TrustedOrigins: []string{origin}}

			err := configvalidator.Validate(&cfg)
			require.ErrorIs(t, err, httprouter.ErrInvalidOrigin)
			assert.Equal(t, map[string]error{"csrf.trusted_origins": httprouter.ErrInvalidOrigin}, byKey(t, err))
		})
	}
}

func TestConfigAcceptsWellFormedOrigins(t *testing.T) {
	t.Parallel()

	origins := []string{"https://app.example.com", "http://localhost:8080"}

	spec := plain()
	spec.Config.CORS = httprouter.CORSConfig{Enabled: true, AllowOrigins: origins}
	spec.Config.CSRF = httprouter.CSRFConfig{TrustedOrigins: origins}
	spec.CSRF = httprouter.CSRFSettings{Enabled: true}

	require.NoError(t, configvalidator.Validate(&spec.Config))

	router(t, spec)
}

func TestConfigReportsShapeProblemsFirst(t *testing.T) {
	t.Parallel()

	cfg := plain().Config
	cfg.Port = 70000
	cfg.Host = "localhost:80"
	cfg.CORS = httprouter.CORSConfig{Enabled: true}

	assert.ElementsMatch(
		t,
		[]string{"port", "host"},
		slices.Collect(maps.Keys(byKey(t, configvalidator.Validate(&cfg)))),
	)

	cfg.Port = 8080
	cfg.Host = "localhost"

	assert.Equal(t, map[string]error{"cors.allow_origins": httprouter.ErrCORSNoOrigins},
		byKey(t, configvalidator.Validate(&cfg)))
}

func TestConfigRejectsAWildcardTrustedOrigin(t *testing.T) {
	t.Parallel()

	cfg := plain().Config
	cfg.CSRF = httprouter.CSRFConfig{TrustedOrigins: []string{"*"}}

	err := configvalidator.Validate(&cfg)
	require.ErrorIs(t, err, httprouter.ErrInvalidOrigin)
	assert.Equal(t, map[string]error{"csrf.trusted_origins": httprouter.ErrInvalidOrigin}, byKey(t, err))
}

func TestConfigAcceptsAWildcardAllowedOrigin(t *testing.T) {
	t.Parallel()

	spec := plain()
	spec.Config.CORS = httprouter.CORSConfig{Enabled: true, AllowOrigins: []string{"*", "https://app.example.com"}}

	require.NoError(t, configvalidator.Validate(&spec.Config))

	router(t, spec)
}
