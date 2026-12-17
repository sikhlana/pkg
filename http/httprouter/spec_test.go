package httprouter_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configsize"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httprouter"
)

func TestSpecZeroValuesUseDefaults(t *testing.T) {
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

func TestSettingsRejectNegativeLimits(t *testing.T) {
	t.Parallel()

	spec := plain()
	spec.BodyLimit = -1
	spec.ContextTimeout = -1

	_, err := httprouter.NewProvider(httprouter.ProviderParams{})(spec, nil)

	assert.Equal(t, map[string]error{
		"Settings.BodyLimit":      &configvalidator.RuleError{Tag: "gte", Param: "0"},
		"Settings.ContextTimeout": &configvalidator.RuleError{Tag: "gte", Param: "0"},
	}, byKey(t, err))
}

func TestSettingsBodyLimitIsASize(t *testing.T) {
	t.Parallel()

	spec := plain()
	spec.BodyLimit = 2 * configsize.KiB

	e := router(t, spec, echoBody)

	atLimit := do(e, request(t, http.MethodPost, "/echo", strings.Repeat("a", 2048)))
	assert.Equal(t, http.StatusOK, atLimit.Code)

	overLimit := do(e, request(t, http.MethodPost, "/echo", strings.Repeat("a", 2049)))
	requireProblem(t, overLimit, http.StatusRequestEntityTooLarge)
}

func TestSettingsRejectAWildcardWithCredentials(t *testing.T) {
	t.Parallel()

	spec := plain()
	spec.Config.CORS = httprouter.CORSConfig{Enabled: true, AllowOrigins: []string{"*"}}
	spec.CORS = httprouter.CORSSettings{AllowCredentials: true}

	require.NoError(t, configvalidator.Validate(&spec.Config))

	_, err := httprouter.NewProvider(httprouter.ProviderParams{})(spec, nil)

	require.ErrorIs(t, err, httprouter.ErrCORSWildcardCredentials)
	assert.Equal(t, map[string]error{"Settings.CORS.AllowCredentials": httprouter.ErrCORSWildcardCredentials},
		byKey(t, err))
}

func TestSettingsCheckEnabledCSRF(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		csrf httprouter.CSRFSettings
		key  string
		want error
	}{
		{
			name: "unknown samesite mode",
			csrf: httprouter.CSRFSettings{Enabled: true, CookieSameSite: "Lax"},
			key:  "Settings.CSRF.CookieSameSite",
			want: httprouter.ErrCSRFInvalidSameSite,
		},
		{
			name: "samesite none without secure",
			csrf: httprouter.CSRFSettings{Enabled: true, CookieSameSite: "none"},
			key:  "Settings.CSRF.CookieSameSite",
			want: httprouter.ErrCSRFSameSiteNoneRequiresSecure,
		},
		{
			name: "cookie source",
			csrf: httprouter.CSRFSettings{Enabled: true, TokenLookup: "cookie:_csrf"},
			key:  "Settings.CSRF.TokenLookup",
			want: httprouter.ErrCSRFInvalidTokenLookup,
		},
		{
			name: "entry without a name",
			csrf: httprouter.CSRFSettings{Enabled: true, TokenLookup: "header:X-CSRF-Token,query:"},
			key:  "Settings.CSRF.TokenLookup",
			want: httprouter.ErrCSRFInvalidTokenLookup,
		},
		{
			name: "entry with a space",
			csrf: httprouter.CSRFSettings{Enabled: true, TokenLookup: "header:X-CSRF-Token, form:csrf"},
			key:  "Settings.CSRF.TokenLookup",
			want: httprouter.ErrCSRFInvalidTokenLookup,
		},
		{
			name: "negative cookie max age",
			csrf: httprouter.CSRFSettings{Enabled: true, CookieMaxAge: -1},
			key:  "Settings.CSRF.CookieMaxAge",
			want: &configvalidator.RuleError{Tag: "gte", Param: "0"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			spec := plain()
			spec.CSRF = tt.csrf

			_, err := httprouter.NewProvider(httprouter.ProviderParams{})(spec, nil)

			assert.Equal(t, map[string]error{tt.key: tt.want}, byKey(t, err))
		})
	}
}

func TestSettingsAcceptValidCSRF(t *testing.T) {
	t.Parallel()

	spec := plain()
	spec.Config.CSRF = httprouter.CSRFConfig{CookieSecure: true}
	spec.CSRF = httprouter.CSRFSettings{
		Enabled:        true,
		CookieSameSite: "none",
		TokenLookup:    "header:Authorization:Bearer ,query:csrf,form:_csrf,param:csrf",
	}

	router(t, spec)
}

func TestSettingsIgnoreDisabledCSRF(t *testing.T) {
	t.Parallel()

	spec := plain()
	spec.CSRF = httprouter.CSRFSettings{CookieSameSite: "sideways", TokenLookup: "cookie:_csrf", CookieMaxAge: -1}

	e := router(t, spec, route{method: http.MethodPost, path: "/x", h: text("x")})

	w := do(e, request(t, http.MethodPost, "/x", ""))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Header().Get("Set-Cookie"), "_csrf=")
}

func TestSettingsCSRFTokenUnderTheContextKey(t *testing.T) {
	t.Parallel()

	spec := plain()
	spec.CSRF = httprouter.CSRFSettings{Enabled: true, ContextKey: "token"}

	e := router(t, spec, route{method: http.MethodGet, path: "/form", h: func(c *echo.Context) error {
		token, _ := c.Get("token").(string)

		return c.String(http.StatusOK, token)
	}})

	w := do(e, request(t, http.MethodGet, "/form", ""))
	require.Equal(t, http.StatusOK, w.Code)
	assert.NotEmpty(t, w.Body.String())
	assert.Contains(t, w.Header().Get("Set-Cookie"), "_csrf="+w.Body.String())
}
