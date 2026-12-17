package httprouter

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/labstack/echo/v5/middleware"

	"go.saifmahmud.name/pkg/config/configsize"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpserver"
)

const (
	// DefaultBodyLimit bounds a request body when [Settings.BodyLimit] is zero: 1 MiB.
	DefaultBodyLimit = configsize.MiB

	// DefaultContextTimeout ends each request's context when [Settings.ContextTimeout] is zero. It sits below
	// httpserver's DefaultWriteTimeout, so a handler gives up and renders a 503 before net/http cuts the connection.
	DefaultContextTimeout = 2500 * time.Millisecond
)

// settingsKey prefixes the field path a Settings problem is reported under.
const settingsKey = "Settings."

// Spec is what a router is built from: the operator's [Config] beside the developer's [Settings], each embedding its
// httpserver counterpart. A [ProvideServer] constructor returns one, and the [Provider] takes one.
type Spec struct {
	// Config is the router's operator config, as configloader loads it.
	Config Config

	Settings
}

// Settings is a router's developer settings: its server's, embedded, its body limit and context timeout, and the CORS
// and CSRF settings code relies on, the same in every environment. Each zero means its default. The [Provider] checks
// them, reporting each problem under its field path, such as Settings.ContextTimeout; httpserver's are checked by
// httpserver's Provider when the server is built.
type Settings struct {
	// Settings is the server's settings: its timeouts, drain delay, TLS reload interval and unencrypted HTTP/2. The
	// squash puts its problems under their promoted path, Settings.ReadTimeout.
	httpserver.Settings `mapstructure:",squash"`

	// BodyLimit bounds a request body; a larger one is rejected with a 413. Zero means [DefaultBodyLimit].
	BodyLimit configsize.Bytes `validate:"gte=0"`

	// ContextTimeout ends each request's context after it, and a handler that fails because of it renders a 503. Zero
	// means [DefaultContextTimeout]. Keep it below the server's write timeout, after which net/http cuts the response.
	ContextTimeout time.Duration `validate:"gte=0"`

	// CORS is the cross-origin settings, used when [CORSConfig.Enabled] turns CORS on, and checked only then.
	CORS CORSSettings `validate:"-"`

	// CSRF is the CSRF settings, checked only when they're enabled.
	CSRF CSRFSettings `validate:"-"`
}

// CORSSettings is a router's cross-origin developer settings: what a preflight allows and a client may read, which the
// API's own contract decides.
type CORSSettings struct {
	// AllowMethods lists the methods a preflight allows. Empty means the route's own methods, or GET, HEAD, PUT,
	// PATCH, POST and DELETE.
	AllowMethods []string

	// AllowHeaders lists the request headers a preflight allows. Empty echoes the headers the preflight asks for.
	AllowHeaders []string

	// AllowCredentials lets requests carry credentials. It can't be paired with the "*" origin.
	AllowCredentials bool

	// ExposeHeaders lists the response headers a client may read.
	ExposeHeaders []string

	// MaxAge is how long, in seconds, a client may cache a preflight's answer. Zero sends no Access-Control-Max-Age.
	MaxAge int `validate:"gte=0"`
}

// CSRFSettings is a router's CSRF developer settings, used only when Enabled. A request whose Sec-Fetch-Site header
// says it's same-origin passes without a token; any other state-changing request needs a token matching its cookie.
type CSRFSettings struct {
	// Enabled installs the CSRF middleware.
	Enabled bool

	// TokenLength is the length of a generated token. Zero means 32.
	TokenLength uint8

	// TokenLookup says where a request's token is read from: comma-separated "<source>:<name>" entries, with source
	// header, query, form or param, and a header entry optionally followed by ":<prefix>" to cut. Empty means
	// "header:X-CSRF-Token". A cookie source is refused: the token would be checked against the cookie it came from.
	TokenLookup string

	// ContextKey is the key a handler reads the request's token under, for rendering it into a form. Empty means
	// "csrf".
	ContextKey string

	// CookieName names the cookie holding the token. Empty means "_csrf".
	CookieName string

	// CookiePath is the cookie's Path attribute. Empty sends none.
	CookiePath string

	// CookieMaxAge is the cookie's lifetime in seconds. Zero means 86400.
	CookieMaxAge int `validate:"gte=0"`

	// CookieHTTPOnly marks the cookie HttpOnly.
	CookieHTTPOnly bool

	// CookieSameSite is the cookie's SameSite mode: default, lax, strict or none. Empty means default. "none" needs
	// [CSRFConfig.CookieSecure].
	CookieSameSite string
}

// check returns every problem with s's Settings as a [configvalidator.Errors], each under its field path: the tag
// problems of BodyLimit and ContextTimeout, then, with the Config's CORS enabled, CORS's tag problems and
// [ErrCORSWildcardCredentials] for credentials beside the "*" origin, then, with CSRF enabled, CSRF's tag problems and
// its cross-field checks against the Config's cookie. httpserver's settings are left to httpserver's Provider.
func (s *Spec) check() error {
	results := []error{configvalidator.ValidateField(s, &s.Settings)}

	if s.Config.CORS.Enabled {
		results = append(results, configvalidator.ValidateField(s, &s.Settings.CORS))

		if s.Settings.CORS.AllowCredentials && slices.Contains(s.Config.CORS.AllowOrigins, "*") {
			results = append(results, &configvalidator.Error{
				Key: settingsKey + "CORS.AllowCredentials",
				Err: ErrCORSWildcardCredentials,
			})
		}
	}

	if s.Settings.CSRF.Enabled {
		results = append(results, configvalidator.ValidateField(s, &s.Settings.CSRF))
		results = append(results, s.Settings.CSRF.check(s.Config.CSRF)...)
	}

	var errs configvalidator.Errors

	for _, err := range results {
		if violations, found := errors.AsType[configvalidator.Errors](err); found {
			errs = append(errs, violations...)
		} else if violation, isViolation := errors.AsType[*configvalidator.Error](err); isViolation {
			errs = append(errs, violation)
		}
	}

	if len(errs) == 0 {
		return nil
	}

	return errs
}

// check returns the cross-field problems of enabled CSRF settings beside cfg, each a [*configvalidator.Error] under
// its field path: an unknown SameSite mode, SameSite "none" with a cookie cfg doesn't mark Secure, and an invalid
// token lookup.
func (s CSRFSettings) check(cfg CSRFConfig) []error {
	var errs []error

	if _, ok := sameSiteMode(s.CookieSameSite); !ok {
		errs = append(errs, &configvalidator.Error{
			Key: settingsKey + "CSRF.CookieSameSite",
			Err: fmt.Errorf("%w: %q", ErrCSRFInvalidSameSite, s.CookieSameSite),
		})
	}

	if s.CookieSameSite == "none" && !cfg.CookieSecure {
		errs = append(errs, &configvalidator.Error{
			Key: settingsKey + "CSRF.CookieSameSite",
			Err: ErrCSRFSameSiteNoneRequiresSecure,
		})
	}

	if s.TokenLookup != "" {
		if err := checkTokenLookup(s.TokenLookup); err != nil {
			errs = append(errs, &configvalidator.Error{Key: settingsKey + "CSRF.TokenLookup", Err: err})
		}
	}

	return errs
}

func (s Settings) bodyLimit() configsize.Bytes {
	return cmp.Or(s.BodyLimit, DefaultBodyLimit)
}

func (s Settings) contextTimeout() time.Duration {
	return cmp.Or(s.ContextTimeout, DefaultContextTimeout)
}

// corsConfig returns cfg and s as Echo's CORS middleware takes them.
func corsConfig(cfg CORSConfig, s CORSSettings) middleware.CORSConfig {
	return middleware.CORSConfig{
		AllowOrigins:     cfg.AllowOrigins,
		AllowMethods:     s.AllowMethods,
		AllowHeaders:     s.AllowHeaders,
		AllowCredentials: s.AllowCredentials,
		ExposeHeaders:    s.ExposeHeaders,
		MaxAge:           s.MaxAge,
	}
}

// csrfConfig returns cfg and s as Echo's CSRF middleware takes them. An unknown SameSite mode, which the Provider
// reports, maps to the default mode.
func csrfConfig(cfg CSRFConfig, s CSRFSettings) middleware.CSRFConfig {
	sameSite, _ := sameSiteMode(s.CookieSameSite)

	return middleware.CSRFConfig{
		TokenLength:    s.TokenLength,
		TokenLookup:    s.TokenLookup,
		ContextKey:     s.ContextKey,
		CookieName:     s.CookieName,
		CookieDomain:   cfg.CookieDomain,
		CookiePath:     s.CookiePath,
		CookieMaxAge:   s.CookieMaxAge,
		CookieSecure:   cfg.CookieSecure,
		CookieHTTPOnly: s.CookieHTTPOnly,
		CookieSameSite: sameSite,
		TrustedOrigins: cfg.TrustedOrigins,
	}
}

// sameSiteMode returns the mode a CookieSameSite value names, and false for a value CSRFSettings doesn't accept.
func sameSiteMode(s string) (http.SameSite, bool) {
	switch s {
	case "", "default":
		return http.SameSiteDefaultMode, true
	case "lax":
		return http.SameSiteLaxMode, true
	case "strict":
		return http.SameSiteStrictMode, true
	case "none":
		return http.SameSiteNoneMode, true
	default:
		return http.SameSiteDefaultMode, false
	}
}

// checkTokenLookup returns ErrCSRFInvalidTokenLookup, naming the entry, for the first entry of lookup that isn't
// "<source>:<name>" with source header, query, form or param and a non-empty name. Only a header entry may add a
// third, ":<prefix>" part.
func checkTokenLookup(lookup string) error {
	for entry := range strings.SplitSeq(lookup, ",") {
		parts := strings.SplitN(entry, ":", 3)

		valid := len(parts) >= 2 && parts[1] != ""

		if valid {
			switch parts[0] {
			case "header":
			case "query", "form", "param":
				valid = len(parts) == 2
			default:
				valid = false
			}
		}

		if !valid {
			return fmt.Errorf("%w: %q", ErrCSRFInvalidTokenLookup, entry)
		}
	}

	return nil
}
