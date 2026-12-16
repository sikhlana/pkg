package httprouter_test

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configloader"
	"go.saifmahmud.name/pkg/config/configsize"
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

func TestConfigZeroValuesUseDefaults(t *testing.T) {
	t.Parallel()

	deadline := route{method: http.MethodGet, path: "/deadline", h: func(c *echo.Context) error {
		d, ok := c.Request().Context().Deadline()

		if !ok {
			return c.String(http.StatusOK, "none")
		}

		return c.String(http.StatusOK, time.Until(d).String())
	}}

	e := router(t, plain(), echoBody, deadline)

	atLimit := do(e, request(t, http.MethodPost, "/echo", strings.Repeat("a", int(httprouter.DefaultBodyLimit))))
	assert.Equal(t, http.StatusOK, atLimit.Code)

	overLimit := do(e, request(t, http.MethodPost, "/echo", strings.Repeat("a", int(httprouter.DefaultBodyLimit)+1)))
	requireProblem(t, overLimit, http.StatusRequestEntityTooLarge)

	w := do(e, request(t, http.MethodGet, "/deadline", ""))
	require.Equal(t, http.StatusOK, w.Code)

	left, err := time.ParseDuration(w.Body.String())
	require.NoError(t, err)
	assert.InDelta(t, httprouter.DefaultContextTimeout, left, float64(250*time.Millisecond))
}

func TestConfigReportsServerAndRouterProblemsTogether(t *testing.T) {
	t.Parallel()

	cfg := plain()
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

func TestConfigRejectsNegativeLimits(t *testing.T) {
	t.Parallel()

	cfg := plain()
	cfg.BodyLimit = -1
	cfg.ContextTimeout = -1

	err := configvalidator.Validate(&cfg)

	assert.Equal(t, map[string]error{
		"body_limit":      &configvalidator.RuleError{Tag: "gte", Param: "0"},
		"context_timeout": &configvalidator.RuleError{Tag: "gte", Param: "0"},
	}, byKey(t, err))
}

func TestConfigLoadsOneBlockForAServer(t *testing.T) {
	t.Parallel()

	type app struct {
		API httprouter.Config `mapstructure:"api"`
	}

	path := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(path, []byte(`
[api]
host = "127.0.0.1"
port = 18080
body_limit = 8

[api.cors]
enabled = true
allow_origins = ["https://app.example.com"]
`), 0o600))

	cfg, err := configloader.Load(configloader.Options[app]{Name: "httproutertest", Filename: path})
	require.NoError(t, err)

	assert.Equal(t, 18080, cfg.API.Port)
	assert.Equal(t, configsize.Bytes(8), cfg.API.BodyLimit)

	e := router(t, cfg.API, echoBody)

	requireProblem(t, do(e, request(t, http.MethodPost, "/echo", "123456789")), http.StatusRequestEntityTooLarge)

	w := do(e, preflight(t, "/echo", "https://app.example.com"))
	assert.Equal(t, "https://app.example.com", w.Header().Get(echo.HeaderAccessControlAllowOrigin))
}

func TestConfigBodyLimitIsASize(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte("body_limit: 2KiB\n"), 0o600))

	cfg, err := configloader.Load(configloader.Options[httprouter.Config]{Name: "httproutertest", Filename: path})
	require.NoError(t, err)

	e := router(t, cfg, echoBody)

	atLimit := do(e, request(t, http.MethodPost, "/echo", strings.Repeat("a", 2048)))
	assert.Equal(t, http.StatusOK, atLimit.Code)

	overLimit := do(e, request(t, http.MethodPost, "/echo", strings.Repeat("a", 2049)))
	requireProblem(t, overLimit, http.StatusRequestEntityTooLarge)
}

func TestConfigValidatesEnabledCORS(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cors httprouter.CORSConfig
		want error
	}{
		{
			name: "no origins",
			cors: httprouter.CORSConfig{Enabled: true},
			want: httprouter.ErrCORSNoOrigins,
		},
		{
			name: "wildcard with credentials",
			cors: httprouter.CORSConfig{Enabled: true, AllowOrigins: []string{"*"}, AllowCredentials: true},
			want: httprouter.ErrCORSWildcardCredentials,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := plain()
			cfg.CORS = tt.cors

			err := configvalidator.Validate(&cfg)
			require.ErrorIs(t, err, tt.want)
			assert.Equal(t, map[string]error{"cors.allow_origins": tt.want}, byKey(t, err))
		})
	}
}

func TestConfigValidatesEnabledCSRF(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		csrf httprouter.CSRFConfig
		key  string
		want error
	}{
		{
			name: "unknown samesite mode",
			csrf: httprouter.CSRFConfig{Enabled: true, CookieSameSite: "Lax"},
			key:  "csrf.cookie_same_site",
			want: httprouter.ErrCSRFInvalidSameSite,
		},
		{
			name: "samesite none without secure",
			csrf: httprouter.CSRFConfig{Enabled: true, CookieSameSite: "none"},
			key:  "csrf.cookie_same_site",
			want: httprouter.ErrCSRFSameSiteNoneRequiresSecure,
		},
		{
			name: "cookie source",
			csrf: httprouter.CSRFConfig{Enabled: true, TokenLookup: "cookie:_csrf"},
			key:  "csrf.token_lookup",
			want: httprouter.ErrCSRFInvalidTokenLookup,
		},
		{
			name: "entry without a name",
			csrf: httprouter.CSRFConfig{Enabled: true, TokenLookup: "header:X-CSRF-Token,query:"},
			key:  "csrf.token_lookup",
			want: httprouter.ErrCSRFInvalidTokenLookup,
		},
		{
			name: "entry with a space",
			csrf: httprouter.CSRFConfig{Enabled: true, TokenLookup: "header:X-CSRF-Token, form:csrf"},
			key:  "csrf.token_lookup",
			want: httprouter.ErrCSRFInvalidTokenLookup,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := plain()
			cfg.CSRF = tt.csrf

			err := configvalidator.Validate(&cfg)
			require.ErrorIs(t, err, tt.want)
			assert.Equal(t, map[string]error{tt.key: tt.want}, byKey(t, err))
		})
	}
}

func TestConfigAcceptsValidCSRF(t *testing.T) {
	t.Parallel()

	cfg := plain()
	cfg.CSRF = httprouter.CSRFConfig{
		Enabled:        true,
		CookieSameSite: "none",
		CookieSecure:   true,
		TokenLookup:    "header:Authorization:Bearer ,query:csrf,form:_csrf,param:csrf",
	}

	require.NoError(t, configvalidator.Validate(&cfg))
}

func TestConfigIgnoresDisabledBlocks(t *testing.T) {
	t.Parallel()

	cfg := plain()
	cfg.CORS = httprouter.CORSConfig{AllowOrigins: []string{"*", "app.example.com"}, AllowCredentials: true, MaxAge: -1}
	cfg.CSRF = httprouter.CSRFConfig{
		CookieSameSite: "none",
		TokenLookup:    "cookie:_csrf",
		CookieMaxAge:   -1,
		TrustedOrigins: []string{"https://app.example.com/path"},
	}

	require.NoError(t, configvalidator.Validate(&cfg))

	e := router(t, cfg, get("/x", "x"))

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

			cfg := plain()
			cfg.CORS = httprouter.CORSConfig{Enabled: true, AllowOrigins: []string{origin}}

			err := configvalidator.Validate(&cfg)
			require.ErrorIs(t, err, httprouter.ErrInvalidOrigin)
			assert.Equal(t, map[string]error{"cors.allow_origins": httprouter.ErrInvalidOrigin}, byKey(t, err))
		})

		t.Run("csrf "+origin, func(t *testing.T) {
			t.Parallel()

			cfg := plain()
			cfg.CSRF = httprouter.CSRFConfig{Enabled: true, TrustedOrigins: []string{origin}}

			err := configvalidator.Validate(&cfg)
			require.ErrorIs(t, err, httprouter.ErrInvalidOrigin)
			assert.Equal(t, map[string]error{"csrf.trusted_origins": httprouter.ErrInvalidOrigin}, byKey(t, err))
		})
	}
}

func TestConfigAcceptsWellFormedOrigins(t *testing.T) {
	t.Parallel()

	origins := []string{"https://app.example.com", "http://localhost:8080"}

	cfg := plain()
	cfg.CORS = httprouter.CORSConfig{Enabled: true, AllowOrigins: origins}
	cfg.CSRF = httprouter.CSRFConfig{Enabled: true, TrustedOrigins: origins}

	require.NoError(t, configvalidator.Validate(&cfg))

	router(t, cfg)
}

func TestConfigReportsTagProblemsTogether(t *testing.T) {
	t.Parallel()

	cfg := plain()
	cfg.Port = 70000
	cfg.BodyLimit = -1
	cfg.CORS = httprouter.CORSConfig{Enabled: true}

	keys := make([]string, 0, 2)

	violations, ok := errors.AsType[configvalidator.Errors](configvalidator.Validate(&cfg))
	require.True(t, ok)

	for _, v := range violations {
		e, isError := errors.AsType[*configvalidator.Error](v)
		require.True(t, isError)

		keys = append(keys, e.Key)
	}

	assert.ElementsMatch(t, []string{"port", "body_limit"}, keys)
}

func TestConfigRejectsAWildcardTrustedOrigin(t *testing.T) {
	t.Parallel()

	cfg := plain()
	cfg.CSRF = httprouter.CSRFConfig{Enabled: true, TrustedOrigins: []string{"*"}}

	err := configvalidator.Validate(&cfg)
	require.ErrorIs(t, err, httprouter.ErrInvalidOrigin)
	assert.Equal(t, map[string]error{"csrf.trusted_origins": httprouter.ErrInvalidOrigin}, byKey(t, err))
}

func TestConfigAcceptsAWildcardAllowedOrigin(t *testing.T) {
	t.Parallel()

	cfg := plain()
	cfg.CORS = httprouter.CORSConfig{Enabled: true, AllowOrigins: []string{"*", "https://app.example.com"}}

	require.NoError(t, configvalidator.Validate(&cfg))

	router(t, cfg)
}
