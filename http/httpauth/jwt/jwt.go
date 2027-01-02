// Package jwt verifies JWTs from identity providers: code declares each issuer by name, with its leeway, through
// [DeclareIssuer], and the operator's config gives each one's JWKS URL, the iss its tokens carry and the audiences they
// must hold. A handler takes a named [Verifier] from [Verifiers] in its constructor and turns it into an
// httpauth.Authenticator with [Verifier.Claims] or [Verifier.Resolve] for its guard. Each JWKS is fetched once its
// issuer is asked for, refreshed in the background, and refreshed at once, at most once a minute, for a token whose key
// ID it doesn't hold. Until it's first fetched, its tokens get a 503 and [Verifiers.Ready] fails.
package jwt
