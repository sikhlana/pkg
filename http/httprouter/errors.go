package httprouter

import "errors"

var (
	// ErrNegativeValue reports a negative body_limit or context_timeout. The error carries the field's key.
	ErrNegativeValue = errors.New("value must not be negative")

	// ErrCORSNoOrigins reports enabled CORS settings that allow no origin. The error carries the allow_origins key.
	ErrCORSNoOrigins = errors.New("cors needs at least one allowed origin")

	// ErrCORSWildcardCredentials reports enabled CORS settings that allow the "*" origin with credentials, which Echo
	// refuses as insecure. The error carries the allow_origins key.
	ErrCORSWildcardCredentials = errors.New(`cors can't allow the "*" origin with credentials`)

	// ErrCSRFInvalidSameSite reports enabled CSRF settings whose cookie_same_site isn't default, lax, strict or none.
	// The error carries the key and the value.
	ErrCSRFInvalidSameSite = errors.New("invalid csrf cookie samesite mode")

	// ErrCSRFSameSiteNoneRequiresSecure reports enabled CSRF settings pairing cookie_same_site "none" with a cookie
	// that isn't Secure, which browsers reject. The error carries the cookie_same_site key.
	ErrCSRFSameSiteNoneRequiresSecure = errors.New(`csrf cookie samesite mode "none" requires a secure cookie`)

	// ErrCSRFInvalidTokenLookup reports enabled CSRF settings whose token_lookup isn't a comma-separated list of
	// header, query or form sources, each with a name. The error carries the key and the offending entry.
	ErrCSRFInvalidTokenLookup = errors.New("invalid csrf token lookup")

	// ErrRouteRegistration is returned by a Provider when a handler panics while registering its routes, as Echo does
	// for a second route with the same method and path, or a malformed one. The error names the handler's type and
	// wraps what it panicked with, and ProvideServer adds the server's name.
	ErrRouteRegistration = errors.New("route registration panicked")

	// ErrInvalidName fails startup for a ProvideServer given an empty name, or one with a character other than a
	// letter, a digit, "-", "_" or ".". The error carries the name.
	ErrInvalidName = errors.New("invalid server name")
)
