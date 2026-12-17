package httprouter

import (
	"errors"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrCORSNoOrigins reports enabled CORS settings that allow no origin. The error carries the allow_origins key.
	ErrCORSNoOrigins = errors.New("cors needs at least one allowed origin")

	// ErrCORSWildcardCredentials fails a router's build when its Config enables CORS for the "*" origin and its
	// Settings allow credentials, which Echo refuses as insecure. The error carries the Settings.CORS.AllowCredentials
	// field path.
	ErrCORSWildcardCredentials = errors.New(`cors can't allow the "*" origin with credentials`)

	// ErrInvalidOrigin reports an origin in enabled CORS settings, or a CSRF trusted origin whether or not CSRF is
	// enabled, that isn't "scheme://host[:port]": the scheme or host is missing, or it has a path, query or fragment.
	// Echo refuses such an origin. CORS also allows "*"; a CSRF trusted origin can't be "*". The error carries the
	// allow_origins or trusted_origins key and the origin.
	ErrInvalidOrigin = errors.New("invalid origin")

	// ErrCSRFInvalidSameSite fails a router's build when its enabled CSRF settings' CookieSameSite isn't default,
	// lax, strict or none. The error carries the Settings.CSRF.CookieSameSite field path and the value.
	ErrCSRFInvalidSameSite = errors.New("invalid csrf cookie samesite mode")

	// ErrCSRFSameSiteNoneRequiresSecure fails a router's build when its enabled CSRF settings pair CookieSameSite
	// "none" with a cookie its Config doesn't mark Secure, which browsers reject. The error carries the
	// Settings.CSRF.CookieSameSite field path.
	ErrCSRFSameSiteNoneRequiresSecure = errors.New(`csrf cookie samesite mode "none" requires a secure cookie`)

	// ErrCSRFInvalidTokenLookup fails a router's build when its enabled CSRF settings' TokenLookup isn't a
	// comma-separated list of header, query, form or param sources, each with a name. A cookie source is refused,
	// since the token would be checked against the cookie it came from. The error carries the
	// Settings.CSRF.TokenLookup field path and the offending entry.
	ErrCSRFInvalidTokenLookup = errors.New("invalid csrf token lookup")

	// ErrRouteRegistration is returned by a Provider when a handler panics while registering its routes, as Echo does
	// for a second route with the same method and path, or a malformed one. The error names the handler's type and
	// wraps what it panicked with, and ProvideServer adds the server's name.
	ErrRouteRegistration = errors.New("route registration panicked")

	// ErrInvalidPrefix reports a Mount prefix that's empty, doesn't start with "/" or ends with "/". It fails the
	// router's build wrapped in ErrRouteRegistration. The error carries the prefix.
	ErrInvalidPrefix = errors.New("invalid mount prefix")

	// ErrInvalidName fails startup for a [ProvideServer] given an empty name, or one with a character other than a
	// lowercase letter, a digit, "-" or "_". The error carries the name. It's fxwiring's sentinel, so it also matches
	// another module's invalid name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrInvalidBuild fails startup, in every command, for a [ProvideServer] constructor that isn't a func returning a
	// [Spec], optionally followed by an error, such as one returning the [Config]. The error names the server and the
	// types. It's fxwiring's sentinel, so it also matches another module's invalid build.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild
)
