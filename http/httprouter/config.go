package httprouter

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/labstack/echo/v5/middleware"

	"github.com/sikhlana/pkg/config/configvalidator"
	"github.com/sikhlana/pkg/http/httpserver"
)

const (
	// DefaultBodyLimit bounds a request body, in bytes, when BodyLimit is zero: 1 MiB.
	DefaultBodyLimit int64 = 1 << 20

	// DefaultContextTimeout ends each request's context when ContextTimeout is zero. It sits below httpserver's
	// DefaultWriteTimeout, so a handler gives up and renders a 503 before net/http cuts the connection.
	DefaultContextTimeout = 2500 * time.Millisecond
)

// Config is a router's operator settings, its server's among them. The server's keys sit beside the router's, since
// httpserver.Config is squashed into it.
type Config struct {
	httpserver.Config `mapstructure:",squash"`

	// BodyLimit bounds a request body, in bytes; a larger one is rejected with a 413. Zero means DefaultBodyLimit.
	BodyLimit int64 `mapstructure:"body_limit" validate:"gte=0"`

	// ContextTimeout ends each request's context after it, and a handler that fails because of it renders a 503. Zero
	// means DefaultContextTimeout. Keep it below the server's write timeout, after which net/http cuts the response.
	ContextTimeout time.Duration `mapstructure:"context_timeout" validate:"gte=0"`

	// CORS handles cross-origin requests when enabled. Disabled settings aren't validated.
	CORS CORSConfig `mapstructure:"cors" validate:"-"`

	// CSRF checks CSRF tokens when enabled. Disabled settings aren't validated.
	CSRF CSRFConfig `mapstructure:"csrf" validate:"-"`
}

// CORSConfig is a router's cross-origin settings, used only when Enabled.
type CORSConfig struct {
	// Enabled installs the CORS middleware.
	Enabled bool `mapstructure:"enabled"`

	// AllowOrigins lists the origins allowed, each "scheme://host[:port]" and matched exactly, ignoring case, or "*"
	// for any. At least one is required.
	AllowOrigins []string `mapstructure:"allow_origins"`

	// AllowMethods lists the methods a preflight allows. Empty means the route's own methods, or GET, HEAD, PUT,
	// PATCH, POST and DELETE.
	AllowMethods []string `mapstructure:"allow_methods"`

	// AllowHeaders lists the request headers a preflight allows. Empty echoes the headers the preflight asks for.
	AllowHeaders []string `mapstructure:"allow_headers"`

	// AllowCredentials lets requests carry credentials. It can't be paired with the "*" origin.
	AllowCredentials bool `mapstructure:"allow_credentials"`

	// ExposeHeaders lists the response headers a client may read.
	ExposeHeaders []string `mapstructure:"expose_headers"`

	// MaxAge is how long, in seconds, a client may cache a preflight's answer. Zero sends no Access-Control-Max-Age.
	MaxAge int `mapstructure:"max_age" validate:"gte=0"`
}

// CSRFConfig is a router's CSRF settings, used only when Enabled. A request whose Sec-Fetch-Site header says it's
// same-origin passes without a token; any other state-changing request needs a token matching its cookie.
type CSRFConfig struct {
	// Enabled installs the CSRF middleware.
	Enabled bool `mapstructure:"enabled"`

	// TokenLength is the length of a generated token. Zero means 32.
	TokenLength uint8 `mapstructure:"token_length"`

	// TokenLookup says where a request's token is read from: comma-separated "<source>:<name>" entries, with source
	// header, query, form or param, and a header entry optionally followed by ":<prefix>" to cut. Empty means
	// "header:X-CSRF-Token". A cookie source is refused: the token would be checked against the cookie it came from.
	TokenLookup string `mapstructure:"token_lookup"`

	// ContextKey is the key a handler reads the request's token under, for rendering it into a form. Empty means
	// "csrf".
	ContextKey string `mapstructure:"context_key"`

	// CookieName names the cookie holding the token. Empty means "_csrf".
	CookieName string `mapstructure:"cookie_name"`

	// CookieDomain is the cookie's Domain attribute. Empty sends none.
	CookieDomain string `mapstructure:"cookie_domain"`

	// CookiePath is the cookie's Path attribute. Empty sends none.
	CookiePath string `mapstructure:"cookie_path"`

	// CookieMaxAge is the cookie's lifetime in seconds. Zero means 86400.
	CookieMaxAge int `mapstructure:"cookie_max_age" validate:"gte=0"`

	// CookieSecure marks the cookie Secure. It's required with CookieSameSite "none".
	CookieSecure bool `mapstructure:"cookie_secure"`

	// CookieHTTPOnly marks the cookie HttpOnly.
	CookieHTTPOnly bool `mapstructure:"cookie_http_only"`

	// CookieSameSite is the cookie's SameSite mode: default, lax, strict or none. Empty means default.
	CookieSameSite string `mapstructure:"cookie_same_site"`

	// TrustedOrigins lists origins, each "scheme://host[:port]" and never "*", whose cross-site requests pass without a token when
	// they carry a Sec-Fetch-Site header.
	TrustedOrigins []string `mapstructure:"trusted_origins"`
}

// Validate returns the problems the validate tags can't express, joined, each under its config key: the server's, as
// httpserver defines them, and the CORS and CSRF settings' own, only for those enabled. configvalidator calls it only
// once every tag passed, a negative body_limit or context_timeout and the server's host and port among them, so those
// are reported first and these checks after they're fixed.
func (c Config) Validate() error {
	errs := []error{configvalidator.ValidateField(&c, &c.Config)}

	// Only here, since the fields' validate:"-" keeps disabled settings out of the tag pass too.
	if c.CORS.Enabled {
		errs = append(errs, configvalidator.ValidateField(&c, &c.CORS))
	}

	if c.CSRF.Enabled {
		errs = append(errs, configvalidator.ValidateField(&c, &c.CSRF))
	}

	return errors.Join(errs...)
}

// bodyLimit returns BodyLimit, or DefaultBodyLimit when it's zero.
func (c Config) bodyLimit() int64 {
	return cmp.Or(c.BodyLimit, DefaultBodyLimit)
}

// contextTimeout returns ContextTimeout, or DefaultContextTimeout when it's zero.
func (c Config) contextTimeout() time.Duration {
	return cmp.Or(c.ContextTimeout, DefaultContextTimeout)
}

// Validate returns ErrCORSNoOrigins when no origin is allowed, ErrCORSWildcardCredentials when "*" is allowed with
// credentials, and ErrInvalidOrigin for the first other origin that isn't "scheme://host[:port]", each under
// allow_origins. It checks the settings as if they were enabled; Config.Validate calls it only when they are.
func (c CORSConfig) Validate() error {
	var err error

	switch {
	case len(c.AllowOrigins) == 0:
		err = ErrCORSNoOrigins
	case c.AllowCredentials && slices.Contains(c.AllowOrigins, "*"):
		err = ErrCORSWildcardCredentials
	default:
		// Only Echo's CORS middleware reads "*" as any origin; every other entry must be one.
		err = checkOrigins(slices.DeleteFunc(slices.Clone(c.AllowOrigins), func(o string) bool { return o == "*" }))
	}

	if err != nil {
		return &configvalidator.Error{Key: "allow_origins", Err: err}
	}

	return nil
}

// echoConfig returns the settings as Echo's CORS middleware takes them.
func (c CORSConfig) echoConfig() middleware.CORSConfig {
	return middleware.CORSConfig{
		AllowOrigins:     c.AllowOrigins,
		AllowMethods:     c.AllowMethods,
		AllowHeaders:     c.AllowHeaders,
		AllowCredentials: c.AllowCredentials,
		ExposeHeaders:    c.ExposeHeaders,
		MaxAge:           c.MaxAge,
	}
}

// Validate returns every problem with the settings, joined: ErrCSRFInvalidSameSite for an unknown cookie_same_site,
// ErrCSRFSameSiteNoneRequiresSecure for "none" without cookie_secure, ErrCSRFInvalidTokenLookup for a malformed
// token_lookup, and ErrInvalidOrigin for the first trusted origin that isn't "scheme://host[:port]", "*" included,
// since only CORS reads it as a wildcard. It checks the settings as if they were enabled; Config.Validate calls it
// only when they are.
func (c CSRFConfig) Validate() error {
	var errs []error

	if _, ok := sameSiteMode(c.CookieSameSite); !ok {
		errs = append(errs, &configvalidator.Error{
			Key: "cookie_same_site",
			Err: fmt.Errorf("%w: %q", ErrCSRFInvalidSameSite, c.CookieSameSite),
		})
	}

	if c.CookieSameSite == "none" && !c.CookieSecure {
		errs = append(errs, &configvalidator.Error{Key: "cookie_same_site", Err: ErrCSRFSameSiteNoneRequiresSecure})
	}

	if c.TokenLookup != "" {
		if err := checkTokenLookup(c.TokenLookup); err != nil {
			errs = append(errs, &configvalidator.Error{Key: "token_lookup", Err: err})
		}
	}

	if err := checkOrigins(c.TrustedOrigins); err != nil {
		errs = append(errs, &configvalidator.Error{Key: "trusted_origins", Err: err})
	}

	return errors.Join(errs...)
}

// echoConfig returns the settings as Echo's CSRF middleware takes them. An unknown SameSite mode, which Validate
// reports, maps to the default mode.
func (c CSRFConfig) echoConfig() middleware.CSRFConfig {
	sameSite, _ := sameSiteMode(c.CookieSameSite)

	return middleware.CSRFConfig{
		TokenLength:    c.TokenLength,
		TokenLookup:    c.TokenLookup,
		ContextKey:     c.ContextKey,
		CookieName:     c.CookieName,
		CookieDomain:   c.CookieDomain,
		CookiePath:     c.CookiePath,
		CookieMaxAge:   c.CookieMaxAge,
		CookieSecure:   c.CookieSecure,
		CookieHTTPOnly: c.CookieHTTPOnly,
		CookieSameSite: sameSite,
		TrustedOrigins: c.TrustedOrigins,
	}
}

// sameSiteMode returns the mode a cookie_same_site value names, and false for a value CSRFConfig doesn't accept.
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

// checkOrigins returns ErrInvalidOrigin, naming the origin, for the first of origins that Echo would refuse: one
// without a scheme or host, such as "*", or with a path, query or fragment.
func checkOrigins(origins []string) error {
	for _, o := range origins {
		u, err := url.Parse(o)

		if err != nil || u.Scheme == "" || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("%w: %q", ErrInvalidOrigin, o)
		}
	}

	return nil
}

// checkTokenLookup returns ErrCSRFInvalidTokenLookup, naming the entry, for the first entry of lookup that isn't
// "<source>:<name>" with source header, query, form or param and a non-empty name. Only a header entry may add a
// third, ":<prefix>" part. Echo also reads a cookie source, which is refused here: the token would come from the very
// cookie it's checked against, so the double-submit check would always pass.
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
