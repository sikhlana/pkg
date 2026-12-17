package httprouter

import (
	"errors"
	"fmt"
	"net/url"
	"slices"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpserver"
)

// Config is a router's operator config, its server's among them: the server's keys sit beside the router's. It holds
// what follows the operator's infrastructure and environment, whether CORS is on and for which origins, and the CSRF
// cookie's domain, Secure flag and trusted origins. The router's contract and tuning are the developer's [Settings].
type Config struct {
	httpserver.Config `mapstructure:",squash"`

	// CORS handles cross-origin requests when enabled. Disabled settings aren't validated.
	CORS CORSConfig `mapstructure:"cors" validate:"-"`

	// CSRF holds the CSRF cookie's environment-specific attributes and the trusted origins, used when
	// [CSRFSettings.Enabled] turns CSRF on. Its trusted origins are validated whether or not it's on.
	CSRF CSRFConfig `mapstructure:"csrf"`
}

// CORSConfig is a router's cross-origin operator config: whether CORS is on, and the origins it allows.
type CORSConfig struct {
	// Enabled installs the CORS middleware.
	Enabled bool `mapstructure:"enabled"`

	// AllowOrigins lists the origins allowed, each "scheme://host[:port]" and matched exactly, ignoring case, or "*"
	// for any. At least one is required.
	AllowOrigins []string `mapstructure:"allow_origins"`
}

// CSRFConfig is a router's CSRF operator config: the cookie's attributes that follow the environment, and the origins
// trusted to send cross-site requests without a token. Whether CSRF is on is the developer's [CSRFSettings.Enabled].
type CSRFConfig struct {
	// CookieDomain is the cookie's Domain attribute. Empty sends none.
	CookieDomain string `mapstructure:"cookie_domain"`

	// CookieSecure marks the cookie Secure. It's required with [CSRFSettings.CookieSameSite] "none".
	CookieSecure bool `mapstructure:"cookie_secure"`

	// TrustedOrigins lists origins, each "scheme://host[:port]" and never "*", whose cross-site requests pass without
	// a token when they carry a Sec-Fetch-Site header.
	TrustedOrigins []string `mapstructure:"trusted_origins"`
}

// Validate returns the server's problems, the CSRF trusted origins' and, only when enabled, the CORS settings',
// joined, each under its config key.
func (c Config) Validate() error {
	errs := []error{configvalidator.ValidateField(&c, &c.Config), configvalidator.ValidateField(&c, &c.CSRF)}

	// Only here, since the field's validate:"-" keeps disabled settings out of the tag pass too.
	if c.CORS.Enabled {
		errs = append(errs, configvalidator.ValidateField(&c, &c.CORS))
	}

	return errors.Join(errs...)
}

// Validate returns ErrCORSNoOrigins when no origin is allowed, and ErrInvalidOrigin for the first origin other than
// "*" that isn't "scheme://host[:port]", each under allow_origins. It checks the settings as if they were enabled;
// Config.Validate calls it only when they are. "*" with credentials is checked where the router is built, since
// whether credentials are allowed is the developer's [CORSSettings.AllowCredentials].
func (c CORSConfig) Validate() error {
	var err error

	if len(c.AllowOrigins) == 0 {
		err = ErrCORSNoOrigins
	} else {
		// Only Echo's CORS middleware reads "*" as any origin; every other entry must be one.
		err = checkOrigins(slices.DeleteFunc(slices.Clone(c.AllowOrigins), func(o string) bool { return o == "*" }))
	}

	if err != nil {
		return &configvalidator.Error{Key: "allow_origins", Err: err}
	}

	return nil
}

// Validate returns ErrInvalidOrigin, under trusted_origins, for the first trusted origin that isn't
// "scheme://host[:port]", whether or not CSRF is enabled.
func (c CSRFConfig) Validate() error {
	if err := checkOrigins(c.TrustedOrigins); err != nil {
		return &configvalidator.Error{Key: "trusted_origins", Err: err}
	}

	return nil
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
